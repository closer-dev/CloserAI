"use client";
import { useState } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import type { Proposal } from "./RuleImport";
import { api, post } from "../api/client";
import { categories } from "../components/ReviewAnswer";
import Sources, { type Source } from "../components/Sources";
import ConfirmAction from "../components/ConfirmAction";
import PolicyEditor from "./PolicyEditor";
import PilotReport from "./PilotReport";

const reasons: Record<string, string> = {
  operator_requested: "По просьбе клиента",
  threshold: "Низкая близость",
  term_missing: "Нет нужного термина",
  below_threshold: "Ниже порога",
  duplicate: "Повтор фрагмента",
  limit: "Лимит фрагментов",
  context_limit: "Не хватило места для источников",
  no_candidates: "Нет подходящих документов",
  invalid_response: "Ошибка формата",
  invalid_citation: "Ссылка не подтверждена",
  fact_conflict: "Условие не подтверждено",
  no_answer: "В источниках нет ответа",
  generation_failed: "Модель недоступна",
  search_failed: "Поиск недоступен",
  no_relevant_context: "Недостаточно сведений",
};
export function reason(code?: string) {
  return reasons[code || ""] || "Причина неизвестна";
}
type Gap = {
  id: string;
  title: string;
  occurrences: number;
  chats: number;
  reason: string;
  latest: string;
  responsible?: string;
  examples: string[];
  example_ids: number[];
  proposed?: string;
  approved_answer?: string;
  document_id?: string;
  dismissed?: string;
  fixed_at?: string;
  reopened: number;
};
type Review = {
  message_id: number;
  votes: number;
  question: string;
  answer: string;
  reason?: string;
  sources?: Source[];
  ratings: { category: string; note: string; suggestion: string }[];
};
export type Control = {
  id: string;
  question: string;
  expected: string;
  passed?: boolean;
  answer?: { text: string; sources: Source[] };
  runs: number;
  run_id?: string;
  reviewed_at?: string;
  created_at?: string;
};
type Doc = { id: string; title: string; status: string };
type Props = {
  bot: string;
  tenant: string;
  tab: string;
  initial: string;
  documents: Doc[];
  onTab: (s: string, id?: string) => void;
  onSearch: (q: string) => void;
};

export default function QualityDesk({
  bot,
  tenant,
  tab,
  documents,
  initial,
  onTab,
  onSearch,
}: Props) {
  const [days, period] = useState("7");
  const [proposal, suggest] = useState<Proposal>();
  const [filter, setFilter] = useState("open");
  const cache = useQueryClient();
  const base = "/support/" + bot;
  const root = ["pilot", tenant, bot];
  const issues = tab === "issues";
  const gaps = useQuery({
    queryKey: [...root, "gaps", days],
    queryFn: ({ signal }) =>
      api<Gap[]>(base + "/gaps?days=" + days, { signal }),
    enabled: issues,
  });
  const reviews = useQuery({
    queryKey: [...root, "reviews", days],
    queryFn: ({ signal }) =>
      api<Review[]>(base + "/reviews?days=" + days, { signal }),
    enabled: issues,
  });
  const controls = useQuery({
    queryKey: [...root, "controls"],
    queryFn: ({ signal }) => api<Control[]>(base + "/controls", { signal }),
    enabled: tab !== "report",
  });
  const change = useMutation({
    mutationFn: ({ path, body }: { path: string; body: unknown }) =>
      post(base + path, body),
    onSuccess: async () => {
      await Promise.all([
        cache.invalidateQueries({ queryKey: root }),
        cache.invalidateQueries({ queryKey: ["documents"] }),
      ]);
    },
  });
  const save = (path: string, body: unknown = {}) =>
    change.mutate({ path, body });
  const error = gaps.error || reviews.error || controls.error || change.error;
  function actions(q: string, key: { topic_id?: string; message_id?: number }) {
    return (
      <>
        <div className="pilot-actions">
          <button className="action-link" onClick={() => onSearch(q)}>
            Проверить поиск
          </button>
          <button className="action-link" onClick={() => onTab("versions")}>
            Обновить документ
          </button>
        </div>
        <details>
          <summary>Добавить контрольный вопрос</summary>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              save("/controls", {
                ...key,
                ...Object.fromEntries(new FormData(e.currentTarget)),
              });
            }}
          >
            <label>
              Обезличенный вопрос
              <input
                required
                maxLength={500}
                className="control"
                name="question"
                defaultValue={q}
              />
            </label>
            <label>
              Какое условие нужно проверить
              <input
                required
                maxLength={240}
                className="control"
                placeholder="Например, 349 ₽"
                name="expected"
              />
            </label>
            <button
              disabled={change.isPending}
              className="button button-secondary"
            >
              Сохранить вопрос
            </button>
          </form>
        </details>
      </>
    );
  }
  if (tab === "versions")
    return (
      <PolicyEditor
        {...{ root, base, documents, initial, proposal }}
        controls={controls.data ?? []}
      />
    );
  if (tab === "report")
    return (
      <PilotReport
        {...{ root, base }}
        search={onSearch}
        issues={() => onTab("issues")}
      />
    );
  return (
    <>
      <section className="panel content-card">
        <div className="pilot-actions">
          <h2>Что исправить</h2>
          <select
            aria-label="Период"
            value={days}
            className="control"
            onChange={(e) => period(e.target.value)}
          >
            {[7, 30, 90].map((n) => (
              <option value={n} key={n}>
                {n} дней
              </option>
            ))}
          </select>
          <select
            aria-label="Статус темы"
            className="control"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          >
            <option value="open">В работе</option>
            <option value="done">Исправлено</option>
            <option value="rejected">Отклонено</option>
            <option value="all">Все темы</option>
          </select>
        </div>
        <p>
          До 100 последних отмеченных ответов и 100 самых частых тем за период.
          Перед сохранением удалите личные сведения.
        </p>
        {error && (
          <p className="error" role="alert">
            {error.message}
          </p>
        )}
        {change.isSuccess && <p role="status">Изменения сохранены</p>}
        {reviews.isPending || gaps.isPending ? (
          <p>Загружаем обращения…</p>
        ) : (
          !reviews.data?.length &&
          !gaps.data?.length && <h3>За этот период замечаний пока нет</h3>
        )}
        {reviews.data?.map((r) => (
          <article key={r.message_id} className="pilot-item">
            <small>
              Ответ №{r.message_id} · Оценок {r.votes}
              {r.reason && " · " + reason(r.reason)}
            </small>
            <h3>{r.question || "Исходный вопрос недоступен"}</h3>
            <p>{r.answer}</p>
            <Sources sources={r.sources} />
            {r.ratings.map((v, i) => (
              <div className="pilot-inset" key={i}>
                <strong>{categories[v.category]}</strong> {v.note}
                {v.suggestion && (
                  <>
                    <p>Предложение сотрудника — {v.suggestion}</p>
                    <button
                      className="action-link"
                      onClick={() => {
                        suggest({
                          example: r.question,
                          text: v.suggestion,
                          message: r.message_id,
                          source: r.sources?.[0]?.document_id,
                        });
                        onTab("versions");
                      }}
                    >
                      Подготовить правило
                    </button>
                  </>
                )}
              </div>
            ))}
            {actions(r.question, { message_id: r.message_id })}
          </article>
        ))}
        {gaps.data
          ?.filter(
            (g) =>
              filter === "all" ||
              filter ===
                (g.dismissed
                  ? "rejected"
                  : g.fixed_at && !g.reopened
                    ? "done"
                    : "open"),
          )
          .map((g) => {
            const path = "/gaps/" + g.id;
            const doc = documents.find((d) => d.id === g.document_id);
            return (
              <article key={g.id} className="pilot-item">
                <small>
                  {reason(g.reason)} · {new Date(g.latest).toLocaleString("ru")}{" "}
                  · {g.responsible || "Не назначен"}
                </small>
                <h3>{g.title}</h3>
                <p>
                  Вопросов {g.occurrences} · Диалогов {g.chats}
                  {g.fixed_at && " · Повторов после проверки " + g.reopened}
                </p>
                {g.dismissed && <p>Отклонено — {g.dismissed}</p>}
                {g.examples.map((ex, i) => (
                  <p key={g.example_ids[i]}>
                    {ex}{" "}
                    <button
                      className="action-link"
                      disabled={change.isPending}
                      onClick={() =>
                        save(path + "/edit", { exclude: g.example_ids[i] })
                      }
                    >
                      Исключить пример
                    </button>
                  </p>
                ))}
                {actions(g.title, { topic_id: g.id })}
                {g.document_id ? (
                  <p>
                    Правило ·{" "}
                    {doc?.status === "ready"
                      ? "готово"
                      : doc?.status === "failed"
                        ? "Ошибка, повторите индексацию в документах"
                        : doc
                          ? "Индексируется"
                          : "Проверьте версию в документах"}
                  </p>
                ) : (
                  <>
                    <details>
                      <summary>Подготовить ответ</summary>
                      <form
                        onSubmit={(e) => {
                          e.preventDefault();
                          save(
                            path + "/edit",
                            Object.fromEntries(new FormData(e.currentTarget)),
                          );
                        }}
                      >
                        <label>
                          Черновик ответа
                          <textarea
                            className="control"
                            required
                            name="proposed"
                            maxLength={3200}
                            defaultValue={g.proposed || ""}
                          />
                        </label>
                        <button
                          disabled={change.isPending}
                          className="button button-secondary"
                        >
                          Сохранить черновик
                        </button>
                      </form>
                    </details>
                    {g.proposed && (
                      <div className="pilot-inset">
                        <p>{g.proposed}</p>
                        <ConfirmAction
                          title="Опубликовать ответ?"
                          action="Утвердить"
                          message={
                            "После индексации правило увидят выбранный бот и все боты с общей базой. " +
                            g.title +
                            " — " +
                            g.proposed
                          }
                          disabled={change.isPending}
                          onConfirm={() =>
                            save(path + "/approve", { answer: g.proposed })
                          }
                        >
                          Утвердить правило
                        </ConfirmAction>
                      </div>
                    )}
                  </>
                )}
                <details>
                  <summary>Отклонить с причиной</summary>
                  <form
                    onSubmit={(e) => {
                      e.preventDefault();
                      save(path + "/edit", {
                        ...Object.fromEntries(new FormData(e.currentTarget)),
                        proposed: g.proposed,
                      });
                    }}
                  >
                    <input
                      className="control"
                      aria-label="Причина отклонения"
                      name="dismissed"
                      required
                      maxLength={250}
                    />
                    <button
                      disabled={change.isPending}
                      className="action-link danger"
                    >
                      Отклонить
                    </button>
                  </form>
                </details>
              </article>
            );
          })}
      </section>
      <section className="panel content-card">
        <h2>Контрольные вопросы</h2>
        <p>
          После публикации повторите проверку по действующим документам. До
          одного вызова, расчёт без списания.
        </p>
        {controls.data?.map((c) => (
          <article className="pilot-item" key={c.id}>
            <h3>{c.question}</h3>
            <p>
              Ориентир — {c.expected} · Проверок {c.runs}
            </p>
            {c.answer && (
              <div className="pilot-inset">
                <strong>
                  {c.passed ? "Условие найдено" : "Требуется разбор"}
                </strong>
                <p>{c.answer.text}</p>
                <Sources sources={c.answer.sources} />
                {c.passed &&
                  c.run_id &&
                  (c.reviewed_at ? (
                    <p>
                      Подтверждено владельцем ·{" "}
                      {new Date(c.reviewed_at).toLocaleString("ru")}
                    </p>
                  ) : (
                    <button
                      className="action-link"
                      disabled={change.isPending}
                      onClick={() =>
                        save("/controls/" + c.id + "/verify", {
                          run_id: c.run_id,
                        })
                      }
                    >
                      Подтвердить исправление
                    </button>
                  ))}
              </div>
            )}
            <button
              disabled={change.isPending}
              className="button button-secondary"
              onClick={() => save("/controls/" + c.id + "/recheck")}
            >
              Проверить действующую версию
            </button>
          </article>
        ))}
      </section>
    </>
  );
}
