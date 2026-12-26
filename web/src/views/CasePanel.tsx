"use client";
import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Sparkles, X } from "lucide-react";
import Sources, { type Source } from "../components/Sources";
import { api, post } from "../api/client";
import {
  date,
  Deadline,
  Feedback,
  primary,
  secondary,
  stage,
  type Task,
} from "./Desk";
const moves: Record<string, string[]> = {
  new: ["review", "cancelled"],
  review: ["clarify", "approved", "rejected", "cancelled"],
  clarify: ["review", "cancelled"],
  approved: ["waiting", "received", "cancelled"],
  waiting: ["received", "cancelled"],
  received: ["paid"],
  paid: ["closed"],
};
const languages: Record<string, string> = {
  ru: "Русский",
  en: "Английский",
  kk: "Казахский",
  es: "Испанский",
  hy: "Армянский",
  uz: "Узбекский",
  ka: "Грузинский",
};
type Card = {
  tools: string[];
  count: number;
  language: string;
  site: boolean;
  question: string;
  wait?: { question: string; note: string; due_at: string };
  tasks: Task[];
  orders: {
    reference: string;
    status: string;
    tracking: string;
    expected: string;
    snapshot_at: string;
  }[];
  tickets: { number: number; title: string; state: string }[];
  request?: {
    stage: string;
    reason: string;
    number: number;
    order_number: string;
    responsible: string;
    due_at: string;
    events: { stage: string; note: string; by: string; at: string }[];
  };
};
export type Suggestion = {
  id: string;
  last: number;
  signals?: { tone: string; urgent: boolean; repeated: boolean };
  answer: { handoff: boolean; text: string; sources?: Source[] };
};
type Props = {
  auto?: Suggestion;
  pending: boolean;
  dismiss: () => void;
  path: string;
  name: string;
  writable: boolean;
  owner: boolean;
  initial: string;
  promiseText: string;
  close: () => void;
  insert: (s: Suggestion, text: string) => void;
  clearTask: () => void;
};
export default function CasePanel({
  auto,
  pending,
  dismiss,
  path,
  name,
  writable,
  owner,
  initial,
  promiseText,
  insert,
  close,
  clearTask,
}: Props) {
  const tickets = "/tickets/?bot=" + path.split("/")[2];
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);
  const cache = useQueryClient();
  const [draft, write] = useState(initial),
    [translation, setTranslation] = useState(""),
    [lang, language] = useState("en"),
    [task, describe] = useState(promiseText.slice(0, 500));
  const [suggestion, setSuggestion] = useState<Suggestion>();
  const touched = useRef(false);
  useEffect(() => {
    if (auto && !initial && !touched.current) {
      setSuggestion(auto);
      write(auto.answer.text);
    }
  }, [auto, initial]);
  const card = useQuery({
    queryKey: ["card", path],
    queryFn: () => api<Card>(path),
    refetchInterval: 10000,
  });
  const data = card.data,
    r = data?.request;
  const edit = useMutation({
    mutationFn: (action: string) =>
      post<Suggestion>(path + "/assist", {
        action,
        text: action === "draft" ? "" : draft,
        language: lang,
        expected: suggestion?.last,
      }),
    onSuccess: (result, action) => {
      if (action === "translate") {
        setTranslation(result.answer.text);
        return;
      }
      setTranslation("");
      setSuggestion(result);
      touched.current = true;
      dismiss();
      write(result.answer.text);
    },
  });
  const save = useMutation({
    mutationFn: ({ to, body }: { to: string; body: unknown }) =>
      post(path + "/" + to, body),
    onSuccess: async (_, v) => {
      if (v.to === "tasks") {
        describe("");
        clearTask();
      }
      if (v.to.startsWith("assist/")) {
        touched.current = true;
        dismiss();
        setSuggestion(undefined);
        write(initial);
        setTranslation("");
      }
      await Promise.all(
        ["card", "conversation", "work"].map((k) =>
          cache.invalidateQueries({ queryKey: [k] }),
        ),
      );
    },
  });
  const busy = save.isPending || edit.isPending;
  return (
    <dialog
      className="desk-side"
      ref={ref}
      aria-label="Карточка клиента"
      onCancel={close}
    >
      <div className="desk-stack">
        <header className="desk-line">
          <div>
            <small>Карточка клиента</small>
            <h2>{name}</h2>
          </div>
          <button
            aria-label="Закрыть карточку"
            className="icon-button"
            onClick={close}
          >
            <X size={20} />
          </button>
        </header>
        <Feedback error={card.error} />
        {data && (
          <>
            <section className="desk-box panel">
              <small>
                {data.site ? "Сайт" : "Чат"} · {languages[data.language]} ·
                Обращений {data.count}
              </small>
              <strong>
                {data.wait?.question || data.question || "Нет вопроса"}
              </strong>
              {data.wait && (
                <p>
                  {data.wait.note} · <Deadline value={data.wait.due_at} />
                </p>
              )}
              {data.orders.map((o) => (
                <article key={o.reference}>
                  <strong>
                    Заказ {o.reference} · {o.status}
                  </strong>
                  <p>{[o.expected, o.tracking].filter(Boolean).join(" · ")}</p>
                  {o.snapshot_at && (
                    <small
                      className={
                        Date.now() - Date.parse(o.snapshot_at) > 86400000
                          ? "desk-error"
                          : ""
                      }
                    >
                      Выгрузка {date(o.snapshot_at)}{" "}
                      {Date.now() - Date.parse(o.snapshot_at) > 86400000 &&
                        "· старше суток, уточните статус"}
                    </small>
                  )}
                </article>
              ))}
              {data.tools.map((code) => (
                <LiveSource key={code} path={path} code={code} />
              ))}
              <CustomerHistory path={path} />
              <div className="desk-line">
                <strong>Заявки</strong>
                <a
                  className="desk-link"
                  href={tickets + "&chat=" + path.split("/")[4]}
                >
                  Создать заявку
                </a>
              </div>
              {data.tickets.map((t) => (
                <a
                  key={t.number}
                  className="desk-link"
                  href={tickets + "&ticket=" + t.number}
                >
                  № {t.number} · {t.title}
                </a>
              ))}
            </section>
            {writable && (
              <section className="desk-box panel">
                <h2>
                  <Sparkles size={18} /> Помощник
                </h2>
                <small>
                  ИИ расходует токены. Проверьте факты и личные данные до
                  отправки.
                </small>
                <div className="desk-line">
                  <button
                    className={secondary}
                    disabled={busy || pending}
                    onClick={() => edit.mutate("draft")}
                  >
                    Предложить ответ
                  </button>
                  {[
                    ["short", "Короче"],
                    ["polite", "Вежливее"],
                  ].map(([key, title]) => (
                    <button
                      key={key}
                      className={secondary}
                      disabled={busy || !draft.trim()}
                      onClick={() => edit.mutate(key)}
                    >
                      {title}
                    </button>
                  ))}
                </div>
                {pending && <small role="status">Готовлю черновик…</small>}
                {suggestion?.signals?.tone && (
                  <strong>
                    {suggestion.signals.tone}{" "}
                    {suggestion.signals.urgent && " · Срочно"}{" "}
                    {suggestion.signals.repeated && " · Повторное обращение"}
                  </strong>
                )}
                {suggestion?.answer.handoff && (
                  <p>
                    Для ответа не хватает подтверждённых данных. Уточните их у
                    клиента.
                  </p>
                )}
                <Sources sources={suggestion?.answer.sources} />
                <textarea
                  className="control"
                  disabled={busy}
                  rows={5}
                  aria-label="Черновик"
                  placeholder="Напишите свой текст или запросите предложение"
                  value={draft}
                  maxLength={3000}
                  onChange={(e) => {
                    touched.current = true;
                    write(e.target.value);
                    setTranslation("");
                  }}
                />
                <div className="desk-line">
                  <select
                    className="control"
                    aria-label="Язык перевода"
                    value={lang}
                    onChange={(e) => {
                      language(e.target.value);
                      setTranslation("");
                    }}
                  >
                    {Object.entries(languages).map(([v, n]) => (
                      <option key={v} value={v}>
                        {n}
                      </option>
                    ))}
                  </select>
                  <button
                    disabled={busy || !draft.trim()}
                    className={secondary}
                    onClick={() => edit.mutate("translate")}
                  >
                    Перевести
                  </button>
                </div>
                {translation && (
                  <article>
                    <small>Предпросмотр перевода · оригинал сохранён</small>
                    <p>{translation}</p>
                  </article>
                )}
                {data.language !== "ru" && (
                  <small>
                    При отправке текст переводится автоматически. Язык клиента —{" "}
                    {languages[data.language]}.
                  </small>
                )}
                {edit.isPending && <p role="status">Готовим ответ…</p>}
                <Feedback error={edit.error} />
                {suggestion && (
                  <div className="desk-line">
                    <button
                      className={secondary}
                      disabled={busy}
                      onClick={() =>
                        save.mutate({
                          to: "assist/" + suggestion.id,
                          body: { decision: "declined" },
                        })
                      }
                    >
                      Отклонить
                    </button>
                    <button
                      className={primary}
                      disabled={busy || !draft.trim()}
                      onClick={() => insert(suggestion, draft)}
                    >
                      Вставить в ответ
                    </button>
                  </div>
                )}
              </section>
            )}
            {r && (
              <section className="panel desk-box">
                <h2>
                  Возврат № {r.number} · {stage[r.stage]}
                </h2>
                <p>
                  Заказ {r.order_number} · {r.reason}
                </p>
                <small>
                  {r.responsible || "Не назначен"} ·{" "}
                  <Deadline value={r.due_at} />
                </small>
                {moves[r.stage] && (r.stage !== "received" || owner) ? (
                  <form
                    key={r.stage}
                    onSubmit={(e) => {
                      e.preventDefault();
                      const f = new FormData(e.currentTarget),
                        due = String(f.get("due"));
                      save.mutate({
                        to: "return",
                        body: {
                          from: r.stage,
                          to: f.get("stage"),
                          note: f.get("note"),
                          due_at: due ? new Date(due).toISOString() : null,
                          confirm: true,
                        },
                      });
                    }}
                  >
                    <select
                      className="control"
                      name="stage"
                      aria-label="Следующий этап"
                      required
                      defaultValue=""
                    >
                      <option disabled value="">
                        Следующий этап
                      </option>
                      {moves[r.stage].map((k) => (
                        <option key={k} value={k}>
                          {stage[k]}
                        </option>
                      ))}
                    </select>
                    <input
                      className="control"
                      name="note"
                      maxLength={500}
                      placeholder="Причина или комментарий"
                    />
                    <label>
                      Следующий срок
                      <input
                        className="control"
                        name="due"
                        type="datetime-local"
                      />
                    </label>
                    <label>
                      <input required type="checkbox" />{" "}
                      {r.stage === "received"
                        ? "Деньги уже возвращены. Эта отметка не переводит деньги."
                        : "Подтверждаю переход"}
                    </label>
                    <button disabled={busy} className={primary}>
                      Сохранить этап
                    </button>
                  </form>
                ) : (
                  r.stage === "received" && <p>Выплату подтверждает владелец</p>
                )}
                {r.events.map((v, i) => (
                  <article key={i}>
                    <strong>{stage[v.stage]}</strong>
                    <p>{v.note}</p>
                    <small>
                      {v.by} · {date(v.at)}
                    </small>
                  </article>
                ))}
              </section>
            )}
            <section className="panel desk-box">
              <h2>Следующий шаг</h2>
              {data.tasks.map((t) => (
                <article key={t.id}>
                  <strong>{t.description}</strong>
                  <p>
                    {t.name} · <Deadline value={t.due_at} />
                  </p>
                </article>
              ))}
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  const f = new FormData(e.currentTarget);
                  save.mutate({
                    to: "tasks",
                    body: {
                      description: task,
                      due_at: new Date(String(f.get("due"))).toISOString(),
                    },
                  });
                }}
              >
                <input
                  className="control"
                  required
                  maxLength={500}
                  placeholder="Что обещали клиенту"
                  value={task}
                  onChange={(e) => describe(e.target.value)}
                />
                <label>
                  Выполнить до
                  <input
                    className="control"
                    name="due"
                    type="datetime-local"
                    required
                  />
                </label>
                <button disabled={busy} className={secondary}>
                  Назначить себе
                </button>
              </form>
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  const el = e.currentTarget;
                  save.mutate(
                    {
                      to: "notes",
                      body: { text: new FormData(el).get("note") },
                    },
                    { onSuccess: () => el.reset() },
                  );
                }}
              >
                <input
                  className="control"
                  placeholder="Заметка только для команды"
                  name="note"
                  required
                  maxLength={600}
                />
                <button disabled={busy} className={secondary}>
                  Добавить заметку
                </button>
              </form>
            </section>
          </>
        )}
        <Feedback error={save.error} />
        {save.isSuccess && <p role="status">Сохранено</p>}
      </div>
    </dialog>
  );
}

function LiveSource({ path, code }: { path: string; code: string }) {
  const [ref, set] = useState("");
  const read = useMutation({
    gcTime: 0,
    mutationFn: () =>
      post<{ outcome: string; result: string; at: string }>(
        path + "/data/" + code,
        { reference: ref.trim() },
      ),
  });
  return (
    <details>
      <summary>Данные клиента · {code}</summary>
      <small>
        Только для проверки. Не копируйте личные данные в запрос к ИИ. Для
        бонусного счёта оставьте номер пустым.
      </small>
      <input
        className="control"
        disabled={read.isPending}
        value={ref}
        onChange={(e) => {
          set(e.target.value);
          read.reset();
        }}
        placeholder="Номер заказа, если требуется"
      />
      <button
        className={secondary}
        disabled={read.isPending}
        onClick={() => read.mutate()}
      >
        Запросить данные
      </button>
      <Feedback error={read.error} />
      {read.data && (
        <p className="desk-pre">
          {date(read.data.at)} ·{" "}
          {read.data.outcome === "ok"
            ? read.data.result
            : read.data.outcome === "missing"
              ? "Не найдена единственная запись"
              : "Источник недоступен"}
        </p>
      )}
    </details>
  );
}

type HistoryItem = {
  id: string;
  summary: string;
  excerpt: string;
  last_message_at: string;
  status: string;
  needs_followup: boolean;
  sentiment: string;
};
function CustomerHistory({ path }: { path: string }) {
  const [open, toggle] = useState(false),
    [q, search] = useState(""),
    [offset, move] = useState(0);
  const result = useQuery({
    queryKey: ["history", path, q, offset],
    queryFn: ({ signal }) =>
      api<HistoryItem[]>(
        path + "/history?" + new URLSearchParams({ q, offset: String(offset) }),
        { signal },
      ),
    enabled: open,
  });
  const list = result.data ?? [];
  return (
    <details onToggle={(e) => toggle(e.currentTarget.open)}>
      <summary>История обращений</summary>
      <input
        className="control"
        placeholder="Поиск по переписке"
        maxLength={120}
        value={q}
        onChange={(e) => {
          search(e.target.value);
          move(0);
        }}
      />
      <Feedback error={result.error} />
      {result.isFetching ? (
        <p>Поиск…</p>
      ) : (
        list.length === 0 && <p>Нет совпадений</p>
      )}
      {list.slice(0, 20).map((h) => (
        <article key={h.id}>
          <a className="desk-link" href={"/?chat=" + h.id}>
            {date(h.last_message_at)} ·{" "}
            {h.status === "closed" ? "Закрыто" : "В работе"}
          </a>
          <p>{h.excerpt}</p>
          <small>
            {h.summary} {h.sentiment}{" "}
            {h.needs_followup && "· связаться повторно"}
          </small>
        </article>
      ))}
      <div className="desk-line">
        {offset > 0 && (
          <button className={secondary} onClick={() => move(offset - 20)}>
            Назад
          </button>
        )}
        {list.length > 20 && (
          <button className={secondary} onClick={() => move(offset + 20)}>
            Дальше
          </button>
        )}
      </div>
    </details>
  );
}
