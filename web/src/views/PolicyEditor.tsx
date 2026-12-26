"use client";
import RuleImport, { type Proposal } from "./RuleImport";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";
import ConfirmAction from "../components/ConfirmAction";
import { reason, type Control } from "./QualityDesk";

type Answer = {
  text: string;
  reason?: string;
  handoff: boolean;
  sources?: Source[];
  usage?: {
    prompt_tokens: number;
    completion_tokens: number;
    total_tokens: number;
  };
};
type Case = {
  id: string;
  run_id: string;
  question: string;
  expected: string;
  expectation: Record<string, string>;
  state: string;
  verdict: string;
  changed: boolean;
  before_answer?: Answer;
  after_answer?: Answer;
  reviewed_at?: string;
};
type Draft = {
  web_source?: string;
  created_at: string;
  id: string;
  filename: string;
  original: string;
  status: string;
  error: string;
  index_retryable: boolean;
  state: string;
  base_state: string;
  published: boolean;
};
type Report = {
  cases: Case[];
  suggested: Case[];
  state: string;
  index_status: string;
  truncated: boolean;
  estimate?: string;
  model: string;
};
const states: Record<string, string> = {
  pass: "Пройдено",
  error: "Ошибка",
  failed: "Технический сбой",
  manual: "Нужна проверка",
  pending: "Не готово",
  stale: "Данные изменились",
  draft: "Черновик",
  active: "Опубликовано",
  retired: "В архиве",
  ready: "Готов",
  indexing: "Индексация",
  queued: "В очереди",
};

function Side({ title, answer }: { title: string; answer?: Answer }) {
  return (
    <div className="pilot-inset">
      <h4>{title}</h4>
      {answer ? (
        <>
          <p>
            {answer.handoff
              ? reason(answer.reason)
              : answer.text
                  .split(
                    /(\d[\d ]*(?:₽|рублей|рабочих дней|календарных дней)?)/,
                  )
                  .map((x, i) => (i % 2 ? <mark key={i}>{x}</mark> : x))}
          </p>
          <small>
            {answer.usage
              ? "Токены · вход " +
                answer.usage.prompt_tokens +
                " / выход " +
                answer.usage.completion_tokens
              : "Расход не подтверждён"}
          </small>
          <Sources sources={answer.sources} />
        </>
      ) : (
        <small>Нет ответа</small>
      )}
    </div>
  );
}

export default function PolicyEditor({
  base,
  root,
  documents,
  initial,
  controls,
  proposal,
}: {
  proposal?: Proposal;
  base: string;
  root: string[];
  documents: { id: string; title: string; status: string }[];
  initial: string;
  controls: Control[];
}) {
  const cache = useQueryClient();
  const [id, select] = useState("");
  const [question, setQuestion] = useState("");
  const [expected, setExpected] = useState("");
  const [editing, setEditing] = useState<Case>();
  const [chosen, setChosen] = useState<string[]>([]);
  const drafts = useQuery({
    queryKey: [...root, "drafts"],
    queryFn: ({ signal }) => api<Draft[]>(base + "/drafts", { signal }),
    refetchInterval: (q) =>
      q.state.data?.some((d) => ["pending", "indexing"].includes(d.status))
        ? 1800
        : false,
  });
  const examples = useQuery({
    queryKey: [...root, "examples"],
    queryFn: () => api<string[]>(base + "/examples"),
    enabled: !!id,
  });
  const current = drafts.data?.find((d) => d.id === id);
  const path = base + "/drafts/" + id;
  const report = useQuery({
    queryKey: [...root, "report", id],
    enabled: !!id,
    queryFn: ({ signal }) => api<Report>(path, { signal }),
    refetchInterval: (q) =>
      q.state.data?.cases.some((c) =>
        ["queued", "running"].includes(c.state),
      ) || ["pending", "indexing"].includes(q.state.data?.index_status ?? "")
        ? 1500
        : false,
  });
  function reset() {
    setQuestion("");
    setExpected("");
    setEditing(undefined);
    setChosen([]);
  }
  const run = useMutation({
    mutationFn: ({ url, body }: { url: string; body?: unknown }) =>
      body instanceof FormData
        ? api<{ draft_id?: string }>(url, { method: "POST", body })
        : post<{ draft_id?: string } | undefined>(url, body),
    onSuccess: async (data, vars) => {
      if (data?.draft_id) select(data.draft_id);
      if (!vars.url.endsWith("/review")) reset();
      await Promise.all([
        cache.invalidateQueries({ queryKey: ["pilot", root[1]] }),
        cache.invalidateQueries({ queryKey: ["conversation"] }),
        cache.invalidateQueries({ queryKey: ["documents"] }),
      ]);
    },
  });
  const busy = run.isPending;
  const checks = report.data?.cases ?? [];
  const done = !!checks.length && checks.every((c) => c.verdict === "pass");
  const active =
    current?.state === "draft" &&
    current.base_state === "active" &&
    current.status === "ready";
  const error = run.error || drafts.error || report.error;
  const suggestions =
    report.data?.suggested.filter(
      (s) => !checks.some((c) => c.question === s.question),
    ) ?? [];
  const same = checks.find((c) => c.question === question.trim());
  return (
    <>
      <RuleImport
        {...{ base, documents, proposal }}
        select={(v) => {
          select(v);
          reset();
        }}
      />
      <section className="panel content-card">
        <h2>Новая версия документа</h2>
        <p>
          После публикации правило изменится для ботов, использующих этот
          документ. Видимость в группах сохранится.
        </p>
        <form
          key={initial}
          onSubmit={(e) => {
            e.preventDefault();
            const data = new FormData(e.currentTarget);
            data.set("auto_check", "false");
            run.mutate({
              url: base + "/policies/" + data.get("document") + "/drafts",
              body: data,
            });
          }}
        >
          <div className="pilot-pair">
            <label>
              Действующий документ
              <select
                className="control"
                name="document"
                required
                defaultValue={initial}
              >
                <option value="">Выберите документ</option>
                {documents
                  .filter((d) => d.status === "ready")
                  .map((d) => (
                    <option value={d.id} key={d.id}>
                      {d.title}
                    </option>
                  ))}
              </select>
            </label>
            <label>
              Замена · до 10 МБ
              <input
                className="control"
                type="file"
                name="file"
                accept=".txt,.md,.pdf,.docx"
                required
              />
            </label>
          </div>
          <button className="button button-primary" disabled={busy}>
            Загрузить черновик
          </button>
        </form>
      </section>
      <section className="panel content-card">
        <h2>Версии и проверки</h2>
        {!drafts.data?.length && (
          <p>
            {drafts.isPending ? "Загружаем версии…" : "Черновиков пока нет"}
          </p>
        )}
        {drafts.data?.map((d) => (
          <button
            type="button"
            className="revision-row"
            key={d.id}
            aria-pressed={d.id === id}
            onClick={() => {
              reset();
              select(d.id);
              run.reset();
            }}
          >
            <span>
              {d.web_source && (
                <small>
                  {d.web_source} ·{" "}
                  {new Date(d.created_at).toLocaleDateString("ru")}
                  <br />
                </small>
              )}
              {d.original} → {d.filename} · {d.id.slice(0, 8)}
            </span>
            <strong>
              {d.state === "draft" && d.base_state !== "active"
                ? "Устарел"
                : states[d.state]}{" "}
              · {states[d.status]}
            </strong>
          </button>
        ))}
        {current?.error && <p className="error">{current.error}</p>}
        {current?.index_retryable && (
          <button
            className="action-link"
            onClick={() => run.mutate({ url: "/documents/" + id + "/retry" })}
            disabled={busy}
          >
            Повторить индексацию
          </button>
        )}
        {current?.state === "active" && (
          <button
            className="button button-secondary"
            onClick={() => run.mutate({ url: path + "/restore" })}
            disabled={busy}
          >
            Создать черновик из предыдущей версии
          </button>
        )}
        {active && (
          <>
            <h3>Контрольные вопросы · {checks.length} из 10</h3>
            <p>
              До двух генераций на новый вопрос, до 20 на версию без повторов.
              Расчёт без списания. {report.data?.model} ·{" "}
              {report.data?.estimate
                ? "Ориентир за пару по недавнему расходу — " +
                  report.data.estimate +
                  " ₽"
                : "Цена не настроена или нет истории."}
            </p>
            {!!examples.data?.length && (
              <details>
                <summary>Вопросы из истории за 7 дней</summary>
                <p>
                  Выберите вопрос для редактирования и проверьте обезличивание
                  до отправки модели.
                </p>
                {examples.data.map((v) => (
                  <button
                    type="button"
                    className="revision-row"
                    key={v}
                    onClick={() => {
                      setQuestion(v);
                      setExpected("");
                      setEditing(undefined);
                    }}
                  >
                    {v}
                  </button>
                ))}
              </details>
            )}
            {checks.some((k) => k.changed && k.verdict !== "pass") && (
              <p role="alert" className="desk-warn">
                Ответы изменились. Проверьте потерянные условия и новые ошибки
                до публикации.
              </p>
            )}
            {!!suggestions.length && (
              <details>
                <summary>Предложенные вопросы · {suggestions.length}</summary>
                {report.data?.truncated && (
                  <p>Проверены только первые 128 фрагментов.</p>
                )}
                {suggestions.map((s) => (
                  <label key={s.question} className="pilot-check">
                    <input
                      type="checkbox"
                      checked={chosen.includes(s.question)}
                      onChange={(e) =>
                        setChosen(
                          e.target.checked
                            ? [...chosen, s.question]
                            : chosen.filter((x) => x !== s.question),
                        )
                      }
                    />
                    {s.question}
                  </label>
                ))}
                <button
                  className="button button-secondary"
                  disabled={
                    busy || !chosen.length || chosen.length + checks.length > 10
                  }
                  onClick={() =>
                    run.mutate({
                      url: path + "/check",
                      body: {
                        cases: chosen.map((question) => ({
                          question,
                          expectation: { mode: "manual" },
                        })),
                      },
                    })
                  }
                >
                  Запустить · до {2 * chosen.length} вызовов
                </button>
              </details>
            )}
            <form
              key={editing?.run_id || id}
              onSubmit={(e) => {
                e.preventDefault();
                const rule = Object.fromEntries(new FormData(e.currentTarget));
                if (!rule.source) delete rule.source;
                run.mutate({
                  url: path + "/check",
                  body: { cases: [{ question, expected, expectation: rule }] },
                });
              }}
            >
              {!!controls.length && (
                <label>
                  Из сохранённых проверок
                  <select
                    className="control"
                    value=""
                    onChange={(e) => {
                      const k = controls.find((k) => k.id === e.target.value);
                      if (k) {
                        setEditing(undefined);
                        setQuestion(k.question);
                        setExpected(k.expected);
                      }
                    }}
                  >
                    <option value="">Выберите вопрос</option>
                    {controls.map((c) => (
                      <option key={c.id} value={c.id}>
                        {c.question}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              <label>
                Контрольный вопрос
                <input
                  required
                  className="control"
                  maxLength={500}
                  value={question}
                  onChange={(e) => setQuestion(e.target.value)}
                />
              </label>
              <div className="pilot-pair">
                <label>
                  Действие
                  <select
                    className="control"
                    name="mode"
                    defaultValue={editing?.expectation.mode || "answer"}
                  >
                    <option value="answer">Должен ответить</option>
                    <option value="handoff">Должен передать человеку</option>
                    <option value="manual">Проверю вручную</option>
                  </select>
                </label>
                <label>
                  Текстовый ориентир
                  <input
                    className="control"
                    maxLength={240}
                    placeholder="Например, бесплатна"
                    value={expected}
                    onChange={(e) => setExpected(e.target.value)}
                  />
                </label>
              </div>
              <details>
                <summary>Сумма, срок и источник</summary>
                <div className="pilot-pair">
                  {Object.entries({
                    amount: "Число · 349",
                    comparison: "Сравнение · от, свыше",
                    unit: "Единица · ₽, рабочих дней",
                    start: "Отсчёт · после оплаты",
                    forbidden: "Запрещённое утверждение",
                  }).map(([key, title]) => (
                    <label key={key}>
                      {title}
                      <input
                        className="control"
                        name={key}
                        defaultValue={editing?.expectation[key] || ""}
                      />
                    </label>
                  ))}
                  <label>
                    Источник
                    <select
                      className="control"
                      name="source"
                      defaultValue={editing?.expectation.source || ""}
                    >
                      <option value="">Любой доступный</option>
                      <option value={id}>Только с новой версией</option>
                    </select>
                  </label>
                </div>
              </details>
              <button
                className="button button-primary"
                disabled={busy || (!same && checks.length >= 10)}
              >
                {same && same.state === "done" && same.verdict !== "stale"
                  ? "Пересчитать оценку"
                  : "Проверить до и после"}
              </button>
            </form>
          </>
        )}
        {checks.map((c) => (
          <article className="pilot-item" key={c.id}>
            <span
              className={
                "status-pill tone-" +
                (c.verdict === "pass"
                  ? "green"
                  : c.verdict === "error"
                    ? "red"
                    : "violet")
              }
            >
              {states[c.verdict]}
            </span>
            <h3>{c.question}</h3>
            <p>
              {c.changed ? "Текст изменился" : "Без изменения текста"}
              {c.expected && " · Ориентир — " + c.expected}
            </p>
            <div className="pilot-pair">
              <Side title="Сейчас" answer={c.before_answer} />
              <Side title="После изменения" answer={c.after_answer} />
            </div>
            {active && (
              <div className="pilot-actions">
                <button
                  className="action-link"
                  onClick={() => {
                    setEditing(c);
                    setQuestion(c.question);
                    setExpected(c.expected);
                  }}
                >
                  {c.verdict === "failed" || c.verdict === "stale"
                    ? "Подготовить повтор"
                    : "Изменить условие"}
                </button>
                {c.verdict === "manual" && (
                  <button
                    className="button button-secondary"
                    disabled={busy}
                    onClick={() =>
                      run.mutate({
                        url: path + "/review",
                        body: { check: c.id, run_id: c.run_id },
                      })
                    }
                  >
                    Подтверждаю ответ
                  </button>
                )}
                {["failed", "stale"].includes(c.verdict) && (
                  <button
                    className="action-link"
                    disabled={busy}
                    onClick={() =>
                      run.mutate({
                        url: path + "/check",
                        body: {
                          cases: [
                            {
                              question: c.question,
                              expected: c.expected,
                              expectation: c.expectation,
                            },
                          ],
                        },
                      })
                    }
                  >
                    Перезапустить · до 2 вызовов
                  </button>
                )}
              </div>
            )}
          </article>
        ))}
        {active && (
          <ConfirmAction
            title="Заменить действующий документ?"
            message="Изменение затронет всех ботов с доступом к документу. После публикации повторите контрольный вопрос в разделе «Что исправить»."
            action="Подтвердить публикацию"
            onConfirm={() => run.mutate({ url: path + "/publish" })}
            disabled={busy || !done}
          >
            Опубликовать версию
          </ConfirmAction>
        )}
        {error && (
          <p className="error" role="alert">
            {error.message}
          </p>
        )}
      </section>
    </>
  );
}
