"use client";

import { useState, type FormEvent } from "react";
import { BookOpen, FileText, FlaskConical, UploadCloud } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe } from "../api/auth";
import { useBots } from "../api/bots";
import { api, del, patch, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";
import PageHeading from "../components/PageHeading";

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
}

interface Answer {
  answer: string;
  sources: Source[];
  handoff: boolean;
  handoff_reason?: string;
}

export default function KnowledgePage() {
  const me = useMe();
  const owner = me.data?.role === "owner";
  const cache = useQueryClient();
  const bots = useBots();
  const [file, setFile] = useState<File | null>(null);
  const [botID, setBotID] = useState("");
  const [question, setQuestion] = useState("");
  const documents = useQuery({
    queryKey: ["documents"],
    queryFn: () => api<Document[]>("/documents"),
    refetchInterval: ({ state }) => state.data?.some((doc) => doc.status === "pending" || doc.status === "indexing") ? 2000 : false,
  });
  const refresh = () => cache.invalidateQueries({ queryKey: ["documents"] });
  const upload = useMutation({
    mutationFn: (body: FormData) => api<Document>("/documents", { method: "POST", body }),
    onSuccess: refresh,
  });
  const remove = useMutation({ mutationFn: (id: string) => del("/documents/" + id), onSuccess: refresh });
  const publication = useMutation({
    mutationFn: (doc: Document) => patch<void>("/documents/" + doc.id + "/publication", { published: !doc.published }),
    onSuccess: refresh,
  });
  const test = useMutation({
    mutationFn: () => post<Answer>("/rag/test", { question: question.trim(), ...(botID ? { bot_id: botID } : {}) }),
  });

  function submitFile(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!file) return;
    const form = event.currentTarget;
    upload.mutate(new FormData(form), { onSuccess: () => { form.reset(); setFile(null); } });
  }

  return (
    <div className="page-wrap">
      <PageHeading section="Источники" title="База знаний" description="Управляйте документами, по которым отвечает бот, и проверяйте его ответы." icon={BookOpen} />
      <div className="content-grid">
        <section className="panel content-card">
          <div className="card-heading"><span className="summary-icon tone-violet"><FileText size={20} aria-hidden /></span><div><h2>Документы</h2><p>{documents.data ? `Готово к поиску: ${documents.data.filter((doc) => doc.status === "ready").length} из ${documents.data.length}` : "Файлы рабочего пространства"}</p></div></div>
          {owner && (
            <form onSubmit={submitFile} className="upload-zone">
              <label className="upload-label" htmlFor="knowledge-file"><UploadCloud size={19} aria-hidden />Выбрать документ</label>
              <p className="mb-3 text-xs text-slate-500">PDF, TXT, MD или DOCX · до 10 МБ</p>
              <input id="knowledge-file" name="file" type="file" accept=".pdf,.txt,.md,.docx" onChange={(event) => setFile(event.target.files?.[0] ?? null)} className="block w-full text-sm file:mr-3 file:rounded-lg file:border-0 file:bg-white file:px-3 file:py-2 file:font-medium" />
              <button disabled={!file || file.size > 10 * 1024 * 1024 || upload.isPending} className="button button-primary mt-3">
                {upload.isPending ? "Загружаем…" : "Загрузить"}
              </button>
              {file && file.size > 10 * 1024 * 1024 && <p className="mt-2 text-sm text-rose-700" role="alert">Файл больше 10 МБ.</p>}
            </form>
          )}
          {(upload.error || remove.error || publication.error || documents.error) && <p className="my-3 text-sm text-rose-700" role="alert">{(upload.error || remove.error || publication.error || documents.error)?.message}</p>}
          {documents.isPending && <p className="mt-4 text-sm text-slate-500">Загружаем список…</p>}
          {documents.data?.length === 0 && <p className="mt-4 text-sm text-slate-500">Документов пока нет.</p>}
          <ul className="divide-y divide-slate-100">
            {documents.data?.map((doc) => (
              <li key={doc.id} className="document-row">
                <span className="file-icon"><FileText size={17} aria-hidden /></span>
                <div className="min-w-0 flex-1 break-words">
                  <p className="text-sm font-semibold">{doc.title}</p>
                  <p className="break-all text-xs text-gray-500">{doc.filename}</p>
                  {doc.error && <p className="text-xs text-rose-700">{doc.error}</p>}
                </div>
                <span className={"status-pill tone-" + statuses[doc.status][1]}>{statuses[doc.status][0]}</span>
                {doc.published && <span className="status-pill tone-violet">В группах</span>}
                {owner && (doc.status === "ready" || doc.published) && (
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
                {owner && <button type="button" disabled={remove.isPending} className="text-xs font-medium text-rose-700 hover:underline" onClick={() => {
                  if (window.confirm("Удалить документ «" + doc.title + "»?")) remove.mutate(doc.id);
                }}>Удалить</button>}
              </li>
            ))}
          </ul>
        </section>

        {owner && (
          <section className="panel content-card sandbox-card">
            <div className="card-heading"><span className="summary-icon tone-green"><FlaskConical size={20} aria-hidden /></span><div><h2>Проверка ответа</h2><p>Посмотрите, что бот ответит клиенту.</p></div></div>
            <form onSubmit={(event) => { event.preventDefault(); if (question.trim()) test.mutate(); }} className="mt-4 grid gap-3">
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
                {test.isPending ? "Бот ищет ответ…" : "Проверить"}
              </button>
            </form>
            {test.error && <p className="mt-3 text-sm text-rose-700" role="alert">{test.error.message}</p>}
            {test.data && (
              <div aria-live="polite" className="sandbox-result">
                {test.data.handoff && <p className="mb-2 font-semibold text-amber-800">Диалог перешёл бы к специалисту</p>}
                <p className="whitespace-pre-wrap break-words">{test.data.answer}</p>
                <Sources sources={test.data.sources} />
              </div>
            )}
          </section>
        )}
      </div>
    </div>
  );
}
