"use client";

import Automation from "./Automation";
import KnowledgeScope, { useScope } from "../components/KnowledgeScope";
import QualityDesk, { reason } from "./QualityDesk";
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
 detail?: string;
 cited?: Source[];
 search?: {profile:string;ms:number;searches:number;threshold:number;candidates?:(Source&{rejected?:string;pass:number})[]};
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
  const libraryKey = ["documents", me.data?.tenant_id];
  const documents = useQuery({
    queryKey: libraryKey,
    enabled: !!me.data?.tenant_id,
    queryFn: ({ signal }) => api<Document[]>("/documents", { signal }),
    refetchInterval: ({ state }) => state.data?.some((doc) => doc.status === "pending" || doc.status === "indexing") ? 2000 : false,
  });
  const refresh = () => Promise.all([
    cache.invalidateQueries({ queryKey: libraryKey }),
    cache.invalidateQueries({ queryKey: ["pilot", me.data?.tenant_id] }),
    cache.invalidateQueries({ queryKey: ["conversation"] }),
  ]);
  const upload = useMutation({
    mutationFn: (body: FormData) => api<Document>("/documents", { method: "POST", body }),
    onSuccess: (doc) => {
      cache.setQueryData<Document[]>(libraryKey, (docs) => docs ? [doc, ...docs.filter(({ id }) => id !== doc.id)] : [doc]);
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
  const [tab, setTab] = useState("documents");
  const [initial, setInitial] = useState("");
  const selected = bots.data?.find((b) => b.id === botID)?.id || bots.data?.[0]?.id || "";
  const tenant = me.data?.tenant_id || "";
  const scope = useScope(tenant, owner ? selected : "");
  const preview = tab === "test";
  const navigate = (next: string, id = "") => {
    setTab(next);
    setInitial(id);
    window.scrollTo({ top: 0 });
  };
  const switchBot = (id: string) => {
    test.reset();
    setBotID(id);
    setInitial("");
  };
  const visible = (doc: Document) => scope.data && (!scope.data.dedicated || scope.data.documents.includes(doc.id));
  const tabs = {
    documents: "Документы", test: "Проверка ответа", issues: "Что исправить",
    learning:"Самообучение", versions: "Версии", report: "Итоги и расходы", scope: "Доступ",
  };
  const matches = documents.data?.filter((doc) =>
    [doc.title, doc.filename].some((value) => value.toLowerCase().includes(query.trim().toLowerCase())),
  );
  const accepted = upload.data && documents.data?.find((doc) => doc.id === upload.data.id);
  const explanation = test.data?.handoff ? handoffExplanation(test.data.handoff_reason, test.data.failure_stage) : null;

  return (
    <div className="page-wrap">
      <PageHeading title="База знаний" description="Документы для ответов бота и проверка по источникам.">
        {owner && <ActionDialog title={documents.data?.length===0?"Загрузить первый документ":"Загрузить документ"}>{(close) => (
          <section className="content-card">
            <h2><UploadCloud size={21} aria-hidden />Загрузить документ</h2>
            <p>Документы появятся у ботов с общей базой. Для выделенной базы добавьте их во вкладке «Доступ». Для групп нужно отдельное разрешение.</p>
            <DocumentUpload pending={upload.isPending} onUpload={(body, done) => upload.mutate(body, {
              onSuccess: () => { done(); setQuery(""); navigate("documents"); close(); },
            })} />
            {upload.error && <p className="error" role="alert">{upload.error.message}</p>}
          </section>
        )}</ActionDialog>}
      </PageHeading>
      {owner && (
        <div className="bot-picker pilot-tabs" role="group" aria-label="Раздел базы знаний">
          {Object.entries(tabs).map(([key, title]) => (
            <button type="button" key={key} aria-pressed={tab === key} onClick={() => navigate(key)}>{title}</button>
          ))}
        </div>
      )}
      {owner && tab !== "documents" && !preview ? (
        <div className="pilot">
          <div className="pilot-actions">
            <label>Бот
              <select className="control" value={selected} onChange={(e) => switchBot(e.target.value)}>
                {bots.data?.map((b) => <option key={b.id} value={b.id}>@{b.username}</option>)}
              </select>
            </label>
            {scope.data && <p>{scope.data.dedicated ? "Выделенная база · документов " + scope.data.documents.length : "Общая база компании"}</p>}
          </div>
          {scope.error && <p className="error">{scope.error.message}</p>}
          {!selected ? (
            <a className="action-link" href="/settings/">Подключить бота</a>
          ) : tab === "learning" ? <Automation key={selected} bot={selected} learning /> : tab === "scope" ? (
            scope.data && <KnowledgeScope tenant={tenant} bot={selected} key={selected} value={scope.data} documents={documents.data ?? []} />
          ) : (
            <QualityDesk key={tenant + selected} tenant={tenant} bot={selected} tab={tab}
              documents={tab === "versions" ? (documents.data ?? []).filter(visible) : documents.data ?? []}
              initial={initial} onTab={navigate}
              onSearch={(q) => { switchBot(selected); setQuestion(q); navigate("test"); }}
            />
          )}
        </div>
      ) : (<div className="content-grid knowledge-grid" data-preview={owner && preview}>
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
            {accepted.status==="ready" && <button className="action-link" onClick={()=>{setBotID(selected);test.reset();navigate("test")}}>Проверить ответ</button>}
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
                  {owner&&scope.data&&<span className="document-chunks">{scope.data.dedicated?(scope.data.documents.includes(doc.id)?"Доступен @"+(bots.data?.find(b=>b.id===selected)?.username||""):"Вне выбранной базы"):"Общая база"}</span>}
                  {doc.published && <span className="status-pill tone-violet">В группах</span>}
                </div>
                {owner && <div className="document-actions">
                  {doc.status === "ready" && visible(doc) && <button className="action-link" onClick={()=>navigate("versions",doc.id)}>Загрузить новую версию</button>}
                  {doc.index_retryable && <button type="button" className="document-retry" disabled={retry.isPending} onClick={() => retry.mutate(doc.id)}>
                    <RotateCw size={14} aria-hidden />Повторить индексацию
                  </button>}
                  {doc.published ? (
                    <button type="button" className="action-link" disabled={publication.isPending}
                      onClick={() => publication.mutate(doc)}>Снять публикацию</button>
                  ) : doc.status === "ready" && (
                    <ConfirmAction title="Разрешить ответы в группах?" action="Опубликовать"
                      message={`Боты с доступом к документу «${doc.title}» смогут цитировать его в группах, гостевых и инлайн-ответах.`}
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
            <div className="card-heading"><span className="summary-icon tone-green"><Sparkles size={20} aria-hidden /></span><div><h2>Проверка ответа</h2><p>До одного вызова. Расчёт без списания.</p></div></div>
            <form onSubmit={(event) => {
              event.preventDefault();
              const value = question.trim();
              if (!test.isPending && value) test.mutate({ question: value, botID });
            }} className="mt-4 grid gap-3">
              <label className="grid gap-1 text-sm font-medium">
                Настройки бота
                <select value={botID} onChange={(event) => switchBot(event.target.value)} className="control font-normal">
                  <option value="">Обзор всей базы владельцем</option>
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
                {test.data.detail && <p>{reason(test.data.detail)}</p>}
                {!!test.data.search?.searches && (
                  <details>
                    <summary>Как искали ответ · {test.data.search.ms} мс</summary>
                    <p>Индекс {test.data.search.profile} · порог {test.data.search.threshold.toFixed(2)} · поисков {test.data.search.searches}</p>
                    {test.data.search.candidates?.map((c, i) => (
                      <p key={i}>
                        {c.pass}. {c.title} {c.section} · {c.similarity.toFixed(3)} ·{" "}
                        {c.rejected ? reason(c.rejected)
                          : test.data?.cited?.some((x) => x.chunk_id === c.chunk_id) ? "Цитата"
                          : test.data?.sources.some((x) => x.chunk_id === c.chunk_id) ? "Отобран"
                          : "За пределами контекста"}
                      </p>
                    ))}
                  </details>
                )}
                <Sources sources={test.data.sources} />
              </div>
            )}
          </section>
        )}
      </div>)}
    </div>
  );
}
