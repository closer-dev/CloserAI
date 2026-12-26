"use client";
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../api/client";

type Stats = Record<string, number | null>;
type Spend = {
  purpose: string;
  model?: string;
  attempts: number;
  unknown: number;
  incomplete: number;
  input?: string;
  output?: string;
  cost?: string;
  markup?: string;
  estimate?: string;
  markup_percent?: string;
  per_solution?: string;
};
type Report = {
  from: string;
  to: string;
  as_of: string;
  stats: Stats;
  topics: { topic?: string; n: number; examples: string[] }[];
  spend: Spend[];
  history: {
    id: string;
    model: string;
    purpose: string;
    state: string;
    started: string;
    total_tokens?: number;
    estimate?: string;
  }[];
};
const names: Record<string, string> = {
  total: "Всего",
  assist: "Помощник оператора",
  chat: "Ответ",
  series: "Серия",
  before: "До изменения",
  after: "После изменения",
  sandbox: "Проверка ответа",
  recheck: "Повторная проверка",
  personal: "Личные файлы",
  group: "Группа",
  translation: "Перевод",
  speech: "Распознавание речи",
};
function download(r: Report) {
  const lines = [
    ["Начало", r.from],
    ["Конец без включения", r.to],
    ["На дату", r.as_of],
    [
      "Решение",
      "Подтверждение без человека и повтора той же темы за 48 часов включительно",
    ],
    ["Знаменатель", "Все обращения по базе с завершённым наблюдением"],
    ...Object.entries(r.stats),
    ...Object.entries(r.spend[0]).map(([k, v]) => ["usage_" + k, v]),
  ];
  const link = document.createElement("a");
  link.href = URL.createObjectURL(
    new Blob(["\ufeff" + lines.map((row) => row.join(";")).join("\r\n")], {
      type: "text/csv;charset=utf-8",
    }),
  );
  link.download = "closerai-pilot.csv";
  link.click();
  URL.revokeObjectURL(link.href);
}
export default function PilotReport({
  base,
  root,
  issues,
  search,
}: {
  base: string;
  root: string[];
  issues: () => void;
  search: (question: string) => void;
}) {
  const [filters, setFilters] = useState("days=30");
  const report = useQuery({
    queryKey: [...root, "analytics", filters],
    queryFn: ({ signal }) =>
      api<Report>(base + "/report?" + filters, { signal }),
  });
  const data = report.data;
  const s = data?.stats;
  const total = data?.spend[0];
  return (
    <>
      <section className="panel content-card">
        <h2>Поддержка в Telegram</h2>
        <p>
          Обращения по базе знаний. Одна группа уточнений считается одним
          вопросом.
        </p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const params = new URLSearchParams();
            new FormData(e.currentTarget).forEach((v, k) =>
              params.set(k, String(v)),
            );
            setFilters(params.toString());
          }}
        >
          <div className="pilot-actions">
            <label>
              Дней
              <input
                className="control"
                name="days"
                type="number"
                min="1"
                max="366"
                defaultValue="30"
                required
              />
            </label>
            <label>
              По дату
              <input className="control" type="date" name="end" />
            </label>
            <label>
              Часовой пояс
              <input
                className="control"
                defaultValue="Europe/Moscow"
                name="zone"
                required
              />
            </label>
            <label className="pilot-check">
              <input type="checkbox" value="1" name="previous" />
              Предыдущий период
            </label>
          </div>
          <details>
            <summary>Оценить сэкономленное время</summary>
            <div className="pilot-actions">
              {Object.entries({
                minutes: "Минут на решение",
                extra: "Минут на передачу",
                review: "Часов контроля",
              }).map(([key, label]) => (
                <label key={key}>
                  {label}
                  <input
                    className="control"
                    name={key}
                    type="number"
                    min="0"
                    step="any"
                  />
                </label>
              ))}
            </div>
          </details>
          <button className="button button-secondary">Применить</button>
        </form>
        {report.error && (
          <p role="alert" className="error">
            {report.error.message}
          </p>
        )}
        {report.isPending && <p>Собираем показатели…</p>}
        {data && s && (
          <>
            <small>
              {data.from.slice(0, 10)} — {data.to.slice(0, 10)} без последнего
              дня · расчёт на {new Date(data.as_of).toLocaleString("ru")}
            </small>
            <div className="pilot-metrics">
              {Object.entries({
                Обращения: s.total,
                "Решено без сотрудника": s.mature
                  ? s.solved + " из " + s.mature + " · " + s.percent + "%"
                  : "Недостаточно данных",
                Переданы: s.handed,
                "Без подтверждения": s.unconfirmed,
                Повторились: s.repeated,
                "Ещё наблюдаем": s.observing,
                "Тема неизвестна": s.unknown + " из " + s.total,
                "Не решены": s.unresolved,
                "Сбой поиска или генерации": s.technical,
                "Прямая просьба о сотруднике": s.explicit_staff,
              }).map(([key, v]) => (
                <div key={key} className="pilot-inset">
                  <small>{key}</small>
                  <h3>{v}</h3>
                </div>
              ))}
            </div>
            <p>
              В зачёт идут подтверждённые ответы с известной темой без участия
              сотрудника и повтора по той же теме за 48 часов включительно.
              Отсчёт начинается с подтверждения, при его отсутствии с ответа.
              Молчание не считается решением. В знаменателе все вопросы с
              завершённым наблюдением.
            </p>
            {s.hours != null && (
              <h3>Чистая экономия · {s.hours.toLocaleString("ru")} ч</h3>
            )}
            <h3>Медиана и p95 в секундах</h3>
            {Object.entries({
              single: "Один вопрос",
              series: "Серия",
              wait: "Ожидание сотрудника",
            }).map(([k, v]) => (
              <p key={k}>
                {v} · {s[k + "_p50"]?.toFixed(1) ?? "—"} /{" "}
                {s[k + "_p95"]?.toFixed(1) ?? "—"}
              </p>
            ))}
            {!!data.topics.length && (
              <>
                <h3>Частые передачи</h3>
                {data.topics.map((t) => (
                  <details key={t.topic ?? ""}>
                    <summary>
                      {t.topic || "Тема неизвестна"} · {t.n}
                    </summary>
                    {!t.examples.length && (
                      <p>Нет доступных примеров из отчёта о пробелах.</p>
                    )}
                    {t.examples.map((example, i) => (
                      <div key={i} className="pilot-inset">
                        <p>{example}</p>
                        <button
                          className="action-link"
                          onClick={() => search(example)}
                        >
                          Проверить поиск
                        </button>
                      </div>
                    ))}
                  </details>
                ))}
                <button className="action-link" onClick={issues}>
                  К разбору вопросов
                </button>
              </>
            )}
            <button
              className="button button-secondary"
              onClick={() => download(data)}
            >
              Скачать итоги CSV
            </button>
          </>
        )}
      </section>
      {data && total && (
        <section className="panel content-card">
          <h2>Расходы на ИИ</h2>
          <p>Расчёт без списания. Подписка учитывается отдельно.</p>
          <p>
            Себестоимость всех вызовов за период на подтверждённое решение ·{" "}
            {total.per_solution
              ? total.per_solution + " ₽"
              : "Недостаточно данных"}
          </p>
          {!!total.incomplete && (
            <p>
              Итог неполный. Без подтверждённой стоимости · {total.incomplete}
            </p>
          )}
          {data.spend.map((r, i) => (
            <article key={i} className="pilot-item">
              <h3>
                {names[r.purpose] || r.purpose} {r.model}
              </h3>
              <p>
                Вызовов {r.attempts} · Ожидают сверки {r.unknown} · Вход{" "}
                {r.input ?? "—"} / выход {r.output ?? "—"}
              </p>
              <p>
                Модель · {r.cost ? r.cost + " ₽" : "Цена не настроена"} ·
                Надбавка {r.markup ? r.markup + " ₽" : "—"} ·{" "}
                {r.markup_percent && "Ставка " + r.markup_percent + "% · "}Итог{" "}
                {r.estimate ? r.estimate + " ₽" : "—"}
              </p>
            </article>
          ))}
          <details>
            <summary>Последние 100 попыток</summary>
            {data.history.map((h) => (
              <p className="pilot-item" key={h.id}>
                {new Date(h.started).toLocaleString("ru")} · {names[h.purpose]}{" "}
                · {h.model} ·{" "}
                {
                  (
                    {
                      ok: "Завершено",
                      pending: "Ожидает сверки",
                      error: "Ошибка",
                      cancelled: "Отмена",
                    } as Record<string, string>
                  )[h.state]
                }{" "}
                · {h.total_tokens ?? "—"} токенов · {h.id.slice(0, 8)}
              </p>
            ))}
          </details>
        </section>
      )}
    </>
  );
}
