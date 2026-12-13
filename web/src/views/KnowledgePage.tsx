"use client";

import { useState } from "react";
import { UploadCloud, Search, CheckCircle2, FileText, Sparkles, LoaderCircle, RotateCw, Play } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe } from "../api/auth";
import { useBots } from "../api/bots";
import { api, del, patch, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";
import DocumentUpload from "../components/DocumentUpload";
import ConfirmAction from "../components/ConfirmAction";
import ActionDialog from "../components/ActionDialog";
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
  const [query, setQuery] = useState("");
  const [preview, setPreview] = useState(false);
  const matches = documents.data?.filter((doc) =>
    [doc.title, doc.filename].some((value) => value.toLowerCase().includes(query.trim().toLowerCase())),
  );
  const accepted = upload.data && documents.data?.find((doc) => doc.id === upload.data.id);
  const explanation = test.data?.handoff ? handoffExplanation(test.data.handoff_reason, test.data.failure_stage) : null;

  return (
    <div className="page-wrap">
      <PageHeading title="База знаний" description="Документы для ответов бота и проверка по источникам.">
        {owner && <ActionDialog title="Загрузить документ">{(close) => (
          <section className="content-card">
            <h2><UploadCloud size={21} aria-hidden />Загрузить документ</h2>
            <DocumentUpload pending={upload.isPending} onUpload={(body, done) => upload.mutate(body, {
              onSuccess: () => { done(); setQuery(""); setPreview(false); close(); },
            })} />
            {upload.error && <p className="error" role="alert">{upload.error.message}</p>}
          </section>
        )}</ActionDialog>}
      </PageHeading>
      {owner && <div className="knowledge-switch" role="group" aria-label="Раздел базы знаний">
        <button type="button" aria-pressed={!preview} onClick={() => setPreview(false)}>Документы</button>
        <button type="button" aria-pressed={preview} onClick={() => setPreview(true)}>Проверка ответа</button>
      </div>}
      <div className="content-grid knowledge-grid" data-preview={owner && preview}>
        <section className="panel content-card">
          <div className="card-heading"><span className="summary-icon tone-violet"><FileText size={20} aria-hidden /></span><div><h2>Документы</h2><p>{documents.data ? `Готово к поиску · ${documents.data.filter((doc) => doc.status === "ready").length} из ${documents.data.length}` : "Файлы рабочего пространства"}</p></div></div>
          <label className="search-control">
            <Search size={17} aria-hidden />
            <input type="search" aria-label="Поиск документа" placeholder="Поиск по названию или файлу"
              value={query} onChange={(event) => setQuery(event.target.value)} />
          </label>
          {matches?.length === 0 && !!documents.data?.length && <p className="panel-feedback">Документы не найдены.</p>}
          {accepted && <p className="upload-receipt" role="status">
            <CheckCircle2 size={16} aria-hidden />
            <span>Файл «{accepted.filename}» принят. {accepted.status === "ready" ? "Уже доступен для поиска." :
              accepted.status === "failed" ? "Индексация завершилась ошибкой. Подробности рядом с файлом." :
                "Появится в поиске после индексации."}</span>
          </p>}
          {(upload.error || remove.error || retry.error || publication.error || documents.error) && <p className="my-3 text-sm text-rose-700" role="alert">{(upload.error || remove.error || retry.error || publication.error || documents.error)?.message}</p>}
          {documents.isPending && <p className="mt-4 text-sm text-slate-500">Загружаем список…</p>}
          {documents.data?.length === 0 && <p className="mt-4 text-sm text-slate-500">Документов пока нет.</p>}
          <ul className="document-list">
            {matches?.map((doc) => (
              <li key={doc.id} className="document-row">
                <span className="file-icon">{doc.filename.split(".").at(-1)?.toUpperCase().slice(0, 4)}</span>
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
                  {doc.published ? (
                    <button type="button" className="action-link" disabled={publication.isPending}
                      onClick={() => publication.mutate(doc)}>Снять публикацию</button>
                  ) : doc.status === "ready" && (
                    <ConfirmAction title="Разрешить ответы в группах?" action="Опубликовать"
                      message={`Бот сможет цитировать «${doc.title}» в любых группах, гостевых и инлайн-ответах.`}
                      onConfirm={() => publication.mutate(doc)} disabled={publication.isPending}>
                      Разрешить в группах
                    </ConfirmAction>
                  )}
                  <ConfirmAction danger title="Удалить документ?" message={`«${doc.title}» будет удалён из базы знаний.`}
                    action="Удалить" onConfirm={() => remove.mutate(doc.id)} disabled={remove.isPending}>
                    Удалить
                  </ConfirmAction>
                </div>}
              </li>
            ))}
          </ul>
        </section>

        {owner && (
          <section className="panel content-card sandbox-card">
            <div className="card-heading"><span className="summary-icon tone-green"><Sparkles size={20} aria-hidden /></span><div><h2>Проверка ответа</h2><p>Ответ увидите только вы.</p></div></div>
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
                {test.isPending ? <LoaderCircle size={16} className="pending-spinner" aria-hidden /> : <Play size={15} aria-hidden />}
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
