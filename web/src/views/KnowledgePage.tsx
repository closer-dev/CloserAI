"use client";

import { useState } from "react";
import { BookOpen, CheckCircle2, FileText, FlaskConical, LoaderCircle, RotateCw } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe } from "../api/auth";
import { useBots } from "../api/bots";
import { api, del, patch, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";
import DocumentUpload from "../components/DocumentUpload";
import PageHeading from "../components/PageHeading";
import { handoffExplanation } from "../knowledge-ui";

const statuses = {
  pending: ["В очереди", "neutral"],
  indexing: ["Индексация", "violet"],
  ready: ["Готов", "green"],
  failed: ["Ошибка", "red"],
};

interface Document {
  id: string;
  title: string;
  filename: string;
  status: keyof typeof statuses;
  error?: string;
  published: boolean;
  chunks?: number;
  index_retryable?: boolean;
}

interface Answer {
  answer: string;
  sources: Source[];
  handoff: boolean;
  handoff_reason?: string;
  failure_stage?: string;
}

export default function KnowledgePage() {
  const me = useMe();
  const owner = me.data?.role === "owner";
  const cache = useQueryClient();
  const bots = useBots();
  const [botID, setBotID] = useState("");
  const [question, setQuestion] = useState("");
  const documents = useQuery({
    queryKey: ["documents"],
    queryFn: ({ signal }) => api<Document[]>("/documents", { signal }),
    refetchInterval: ({ state }) => state.data?.some((doc) => doc.status === "pending" || doc.status === "indexing") ? 2000 : false,
  });
  const refresh = () => cache.invalidateQueries({ queryKey: ["documents"] });
  const upload = useMutation({
    mutationFn: (body: FormData) => api<Document>("/documents", { method: "POST", body }),
    onSuccess: (doc) => {
      cache.setQueryData<Document[]>(["documents"], (docs) => docs ? [doc, ...docs.filter(({ id }) => id !== doc.id)] : [doc]);
      void refresh();
    },
  });
  const remove = useMutation({ mutationFn: (id: string) => del("/documents/" + id), onSuccess: refresh });
  const retry = useMutation({ mutationFn: (id: string) => post<void>("/documents/" + id + "/retry"), onSuccess: refresh });
  const publication = useMutation({
    mutationFn: (doc: Document) => patch<void>("/documents/" + doc.id + "/publication", { published: !doc.published }),
    onSuccess: refresh,
  });
  const test = useMutation({
    mutationFn: (input: { question: string; botID: string }) => post<Answer>("/rag/test", {
      question: input.question, ...(input.botID ? { bot_id: input.botID } : {}),
    }),
  });
  const accepted = upload.data && documents.data?.find((doc) => doc.id === upload.data.id);
  const explanation = test.data?.handoff ? handoffExplanation(test.data.handoff_reason, test.data.failure_stage) : null;

  return (
    <div className="page-wrap">
      <PageHeading section="Источники" title="База знаний" description="Управляйте документами, по которым отвечает бот, и проверяйте его ответы." icon={BookOpen} />
      <div className="content-grid">
        <section className="panel content-card">
          <div className="card-heading"><span className="summary-icon tone-violet"><FileText size={20} aria-hidden /></span><div><h2>Документы</h2><p>{documents.data ? `Готово к поиску: ${documents.data.filter((doc) => doc.status === "ready").length} из ${documents.data.length}` : "Файлы рабочего пространства"}</p></div></div>
          {owner && (
            <DocumentUpload pending={upload.isPending} onUpload={(body, done) => upload.mutate(body, { onSuccess: done })} />
          )}
          {accepted && <p className="upload-receipt" role="status">
            <CheckCircle2 size={16} aria-hidden />
            <span>Файл «{accepted.filename}» принят. {accepted.status === "ready" ? "Уже доступен для поиска." :
              accepted.status === "failed" ? "Индексация завершилась ошибкой. Подробности рядом с файлом." :
                "Появится в поиске после индексации."}</span>
          </p>}
          {(upload.error || remove.error || retry.error || publication.error || documents.error) && <p className="my-3 text-sm text-rose-700" role="alert">{(upload.error || remove.error || retry.error || publication.error || documents.error)?.message}</p>}
          {documents.isPending && <p className="mt-4 text-sm text-slate-500">Загружаем список…</p>}
          {documents.data?.length === 0 && <p className="mt-4 text-sm text-slate-500">Документов пока нет.</p>}
          <ul className="divide-y divide-slate-100">
            {documents.data?.map((doc) => (
              <li key={doc.id} className="document-row">
                <span className="file-icon"><FileText size={17} aria-hidden /></span>
                <div className="document-name">
                  <p className="text-sm font-semibold">{doc.title}</p>
                  <p className="break-all text-xs text-gray-500">{doc.filename}</p>
                  {doc.error && <p className={"text-xs " + (doc.status === "failed" ? "text-rose-700" : "text-gray-600")}>{doc.error}</p>}
                </div>
                <div className="document-meta">
                  <span className={"status-pill tone-" + statuses[doc.status][1]}>{statuses[doc.status][0]}</span>
                  {doc.status === "ready" && !!doc.chunks && <span className="document-chunks">Фрагментов {doc.chunks}</span>}
                  {doc.published && <span className="status-pill tone-violet">В группах</span>}
                </div>
                {owner && <div className="document-actions">
                  {doc.index_retryable && <button type="button" className="document-retry" disabled={retry.isPending} onClick={() => retry.mutate(doc.id)}>
                    <RotateCw size={14} aria-hidden />Повторить индексацию
                  </button>}
                  {(doc.status === "ready" || doc.published) && (
                    <button
                      type="button"
                      className="text-xs font-medium text-indigo-700 hover:underline disabled:opacity-50"
                      disabled={publication.isPending}
                      onClick={() => {
                        if (doc.published || window.confirm("Бот сможет цитировать этот документ в любых группах, гостевых и инлайн-ответах. Опубликовать?")) {
                          publication.mutate(doc);
                        }
                      }}
                    >
                      {doc.published ? "Снять публикацию" : "Разрешить в группах"}
                    </button>
                  )}
                  <button type="button" disabled={remove.isPending} className="text-xs font-medium text-rose-700 hover:underline" onClick={() => {
                    if (window.confirm("Удалить документ «" + doc.title + "»?")) remove.mutate(doc.id);
                  }}>Удалить</button>
                </div>}
              </li>
            ))}
          </ul>
        </section>

        {owner && (
          <section className="panel content-card sandbox-card">
            <div className="card-heading"><span className="summary-icon tone-green"><FlaskConical size={20} aria-hidden /></span><div><h2>Проверка ответа</h2><p>Проверьте ответ и источники перед отправкой клиенту.</p></div></div>
            <form onSubmit={(event) => {
              event.preventDefault();
              const value = question.trim();
              if (!test.isPending && value) test.mutate({ question: value, botID });
            }} className="mt-4 grid gap-3">
              <label className="grid gap-1 text-sm font-medium">
                Настройки бота
                <select value={botID} onChange={(event) => setBotID(event.target.value)} className="control font-normal">
                  <option value="">По умолчанию</option>
                  {bots.data?.map((bot) => <option key={bot.id} value={bot.id}>@{bot.username}</option>)}
                </select>
              </label>
              <label className="grid gap-1 text-sm font-medium">
                Вопрос клиента
                <textarea maxLength={4096} required rows={3} value={question} onChange={(event) => setQuestion(event.target.value)} placeholder="Сколько занимает доставка?" className="control resize-y font-normal" />
              </label>
              <button disabled={test.isPending || !question.trim()} className="button button-primary w-fit">
                {test.isPending && <LoaderCircle size={16} className="pending-spinner" aria-hidden />}
                {test.isPending ? "Бот ищет ответ…" : "Проверить"}
              </button>
            </form>
            {test.error && <p className="mt-3 text-sm text-rose-700" role="alert">{test.error.message}</p>}
            {test.data && (
              <div aria-live="polite" className="sandbox-result" data-handoff={test.data.handoff}>
                <p className="sandbox-question">{test.variables?.question}</p>
                <p className="sandbox-result-title">{explanation?.heading ?? "Ответ бота"}</p>
                {explanation?.detail && <p className="mb-2 text-sm">{explanation.detail}</p>}
                {test.data.handoff_reason !== "model_unavailable" && <p className="whitespace-pre-wrap break-words">{test.data.answer}</p>}
                <Sources sources={test.data.sources} />
              </div>
            )}
          </section>
        )}
      </div>
    </div>
  );
}
