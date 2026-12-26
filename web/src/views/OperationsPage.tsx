"use client";
import Automation from "./Automation";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, ShieldCheck, ArrowUpRight } from "lucide-react";
import { api, post } from "../api/client";
import ConfirmAction from "../components/ConfirmAction";
import { Desk, Feedback, date, primary, secondary, put } from "./Desk";
import Scenarios from "./Scenarios";
import Services from "./Services";
import DataTools from "./DataTools";
type Probe = {
  kind: string;
  outcome: string;
  elapsed_ms: number;
  checked_at: string;
};
export type Snapshot = {
  schema: number;
  backup_enabled: boolean;
  managed_backup?: string;
  spent: number;
  verified: number;
  docs: number;
  last_ok: string;
  widget: string | null;
  branches: { code: string; title: string; address: string; hours: string }[];
  guides: { code: string; title: string; keywords: string[] }[];
  probes: Probe[];
  history: {
    started: string;
    model: string;
    purpose: string;
    state: string;
    fallback_reason: string;
    cost: number | null;
    elapsed_ms: number;
  }[];
  metrics: {
    total: number;
    accepted: number;
    edited: number;
    declined: number;
    review_seconds: number;
  };
  first_reply: number;
};
type Info = {
  version: string;
  chat: string;
  embed: string;
  backup: string;
  https: boolean;
  smtp: boolean;
  budget: number;
  snapshot: Snapshot;
};
const names: Record<string, string> = {
  postgres: "PostgreSQL",
  ollama: "Ollama",
  speech: "Распознавание речи",
  primary_api: "Основная модель · API",
  backup_api: "Резервная модель · API",
  telegram: "Telegram API",
  smtp_tcp: "SMTP · соединение",
  backup: "Резерв",
  embed: "Векторизация",
  delivery: "Личный Telegram",
  rag: "Поиск и ответ",
  ok: "Успешно",
  match: "Факт найден в ответе с источником",
  mismatch: "Не совпал факт или нет источника",
  skipped: "Без генерации",
  handoff: "Нужен оператор",
  unavailable: "Сервис не ответил или вернул ошибку",
  missing: "Запись не найдена",
  cancelled: "Прервано",
  error: "Ошибка",
  pending: "В работе",
  temporary: "Сбой API",
  timeout: "Тайм-аут",
};
const label = (v: string) => names[v] ?? v;
const tabs = ["Состояние", "Каналы и сценарии", "База и 1С", "Сервисы"];
function System({ bot }: { bot: string }) {
  const base = "/support/" + bot,
    cache = useQueryClient(),
    [tab, pick] = useState(0);
  const info = useQuery({
    queryKey: ["ops", bot],
    queryFn: () => api<Info>(base + "/operations"),
    refetchInterval: 60000,
  });
  const refresh = () => cache.invalidateQueries({ queryKey: ["ops", bot] });
  const check = useMutation({
    mutationFn: (body: unknown) =>
      post<{ answer: string; outcome?: string; delivery?: string }>(
        base + "/check-live",
        body,
      ),
    onSettled: refresh,
  });
  const config = useMutation({
    mutationFn: ({ to, body }: { to: string; body: unknown }) =>
      put(base + "/" + to, body),
    onSettled: refresh,
  });
  const i = info.data,
    s = i?.snapshot;
  if (!s || !i)
    return info.error ? (
      <Feedback error={info.error} />
    ) : (
      <p>Проверяем настройки…</p>
    );
  const link = s.widget ? location.origin + "/widget/?id=" + s.widget : "";
  const m = s.metrics,
    decisions = m.accepted + m.edited + m.declined;
  return (
    <>
      <div className="desk-tabs">
        {tabs.map((v, k) => (
          <button key={v} aria-pressed={tab === k} onClick={() => pick(k)}>
            {v}
          </button>
        ))}
      </div>
      <Feedback error={info.error || config.error} />
      {tab === 0 && (
        <>
          <Automation bot={bot} />
          <div className="desk-stats">
            {[
              ["Версия приложения", i.version],
              ["Миграция базы", "№ " + s.schema],
              ["Документы в поиске", s.docs],
              ["Операторы с почтой", s.verified],
            ].map(([v, n]) => (
              <div key={v} className="panel">
                <span>{v}</span>
                <strong>{n}</strong>
              </div>
            ))}
          </div>
          <div className="desk-grid">
            <div className="desk-stack">
              <section className="panel desk-box">
                <h2>
                  <Activity size={20} /> Проверка перед показом
                </h2>
                <p>
                  Проверим Telegram, подключение к почте и векторизацию. Для
                  поиска и генерации укажите вопрос и фразу из правильного
                  ответа.
                </p>
                <form
                  onSubmit={(e) => {
                    e.preventDefault();
                    const f = new FormData(e.currentTarget);
                    check.mutate(Object.fromEntries(f));
                  }}
                >
                  <input
                    name="question"
                    maxLength={500}
                    className="control"
                    aria-label="Тестовый вопрос"
                    placeholder="Сколько стоит доставка?"
                  />
                  <input
                    name="expected"
                    maxLength={200}
                    className="control"
                    aria-label="Ожидаемая фраза"
                    placeholder="349 рублей"
                  />
                  <small>
                    Генерация расходует токены. Проверка SMTP не отправляет
                    письма.
                  </small>
                  <div className="desk-line">
                    <button className={primary} disabled={check.isPending}>
                      {check.isPending
                        ? "Проверяем…"
                        : "Проверить перед показом"}
                    </button>
                    <ConfirmAction
                      disabled={check.isPending}
                      title="Отправить тест в Telegram?"
                      action="Отправить"
                      message="Бот отправит одно сообщение на ваш привязанный личный аккаунт."
                      onConfirm={() => check.mutate({ delivery: true })}
                    >
                      Проверить доставку
                    </ConfirmAction>
                  </div>
                </form>
                <Feedback error={check.error} />
                {check.data && (
                  <article role="status">
                    <strong>
                      {label(check.data.outcome || check.data.delivery || "")}
                    </strong>
                    <p>{check.data.answer}</p>
                  </article>
                )}
                {s.probes
                  .filter(
                    (p, k, a) => a.findIndex((v) => v.kind === p.kind) === k,
                  )
                  .map((p) => (
                    <article key={p.kind}>
                      <div className="desk-line">
                        <strong>{label(p.kind)}</strong>
                        <small>
                          {date(p.checked_at)} · {p.elapsed_ms} мс
                        </small>
                      </div>
                      <p
                        className={
                          ["ok", "match"].includes(p.outcome)
                            ? "desk-good"
                            : "desk-warn"
                        }
                      >
                        {label(p.outcome)}
                      </p>
                    </article>
                  ))}
              </section>
              <section className="panel desk-box">
                <h2>Последние запросы</h2>
                {s.history.length === 0 && <p>Запросов ещё нет</p>}
                {s.history.map((a, k) => (
                  <article key={k}>
                    <div className="desk-line">
                      <strong>{a.model}</strong>
                      <small>
                        {date(a.started)} · {a.elapsed_ms ?? "—"} мс
                      </small>
                    </div>
                    <p>
                      {a.purpose} · {label(a.state)}{" "}
                      {a.fallback_reason &&
                        "· резерв / " + label(a.fallback_reason)}{" "}
                      {a.cost != null &&
                        "· " +
                          Number(a.cost).toLocaleString("ru-RU", {
                            maximumFractionDigits: 6,
                          }) +
                          " ₽"}
                    </p>
                  </article>
                ))}
              </section>
            </div>
            <div className="desk-stack">
              <section className="panel desk-box">
                <h2>
                  <ShieldCheck size={19} /> Конфигурация
                </h2>
                {Object.entries({
                  HTTPS:
                    i.https && location.protocol === "https:"
                      ? "Активен"
                      : "Проверьте адрес",
                  SMTP: i.smtp ? "Настроен" : "Не настроен",
                  Генерация: i.chat,
                  Поиск: i.embed,
                  "Успешный запрос": date(s.last_ok),
                }).map(([v, n]) => (
                  <div className="desk-line" key={v}>
                    <span>{v}</span>
                    <strong>{n || "—"}</strong>
                  </div>
                ))}
                <article>
                  <strong>Дневной лимит компании</strong>
                  <p>
                    {s.spent.toLocaleString("ru-RU")} из{" "}
                    {i.budget.toLocaleString("ru-RU")} токенов
                  </p>
                  <progress value={s.spent} max={Math.max(1, i.budget)} />
                  <small>
                    С учётом резервирования. Баланс поставщика API неизвестен.
                  </small>
                </article>
              </section>
              <section className="panel desk-box">
                <h2>Резервная модель</h2>
                <p>{i.backup || "Администратор ещё не подключил второй API"}</p>
                {i.backup && (
                  <>
                    <strong>
                      {s.backup_enabled ? "Переключение включено" : "Выключено"}
                    </strong>
                    {s.managed_backup && (
                      <small>
                        Подключено при развёртывании · {s.managed_backup}
                      </small>
                    )}
                    {s.backup_enabled ? (
                      <button
                        className={secondary}
                        disabled={config.isPending}
                        onClick={() =>
                          config.mutate({ to: "backup", body: { profile: "" } })
                        }
                      >
                        Отключить
                      </button>
                    ) : (
                      <ConfirmAction
                        disabled={config.isPending}
                        title="Разрешить резервный API?"
                        message={
                          "Пробный запрос расходует токены. После успешной проверки при сбоях запрос клиента и фрагменты базы будут передаваться " +
                          i.backup +
                          "."
                        }
                        action="Разрешить и проверить"
                        onConfirm={() =>
                          config.mutate({
                            to: "backup",
                            body: { profile: i.backup },
                          })
                        }
                      >
                        Подключить резерв
                      </ConfirmAction>
                    )}
                  </>
                )}
              </section>
              <section className="panel desk-box">
                <h2>Работа команды · 7 дней</h2>
                <p>
                  Первый ответ специалиста в среднем · {s.first_reply ?? "—"} с
                </p>
                <p>Проверка черновика · {m.review_seconds ?? "—"} с</p>
                <strong>
                  {m.total} предложений · {decisions} решений
                </strong>
                {Object.entries({
                  "Без правок": m.accepted,
                  Изменено: m.edited,
                  Отклонено: m.declined,
                }).map(([k, v]) => (
                  <div className="desk-line" key={k}>
                    <span>{k}</span>
                    <strong>
                      {v}{" "}
                      {decisions > 0 &&
                        "· " + Math.round((v * 100) / decisions) + "%"}
                    </strong>
                  </div>
                ))}
              </section>
            </div>
          </div>
        </>
      )}
      {tab === 1 && (
        <>
          <section className="panel desk-box">
            <div className="desk-line">
              <h2>Чат на сайте</h2>
              <ConfirmAction
                disabled={config.isPending}
                title={link ? "Отключить чат?" : "Включить чат?"}
                action={link ? "Отключить" : "Включить"}
                message={
                  link
                    ? "Чаты с сайта закроются, ссылки и сеансы перестанут работать. Задачи и история сохранятся."
                    : "Чат станет доступен по ссылке. Публичные шаблоны отвечают сразу, остальные вопросы попадают в очередь."
                }
                onConfirm={() =>
                  config.mutate({ to: "widget", body: { enabled: !link } })
                }
              >
                {link ? "Отключить виджет" : "Включить виджет"}
              </ConfirmAction>
            </div>
            <p>
              Личные данные и статусы заказов доступны только в привязанном
              Telegram. Сайт использует отдельную историю.
            </p>
            {link && (
              <>
                <a
                  className="desk-link"
                  href={link}
                  target="_blank"
                  rel="noreferrer"
                >
                  Проверить чат <ArrowUpRight size={17} />
                </a>
                <textarea
                  rows={3}
                  className="control"
                  aria-label="Код для сайта"
                  readOnly
                  onFocus={(e) => e.target.select()}
                  value={
                    '<iframe title="Поддержка" src="' +
                    link +
                    '" width="380" height="580" style="border:0;max-width:100%"></iframe>'
                  }
                />
              </>
            )}
          </section>
          <Scenarios base={base} />
        </>
      )}
      {tab === 2 && (
        <section className="panel desk-box">
          <DataTools bot={bot} />
        </section>
      )}
      {tab === 3 && <Services base={base} snapshot={s} />}
    </>
  );
}
export default function OperationsPage() {
  return (
    <Desk title="Система" subtitle="Состояние сервисов и настройки бота">
      {(bot) => <System bot={bot} />}
    </Desk>
  );
}
