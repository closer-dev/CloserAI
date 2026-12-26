"use client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Snapshot } from "./OperationsPage";
import { api, post } from "../api/client";
import { date, Feedback, secondary, put } from "./Desk";
type Calendar = { code: string; title: string; zone: string };
type Slot = { starts_at: string; available: boolean; state: string };
type Change = { url: string; body: unknown; create?: boolean };
function Slots({
  base,
  cal,
  save,
  busy,
}: {
  base: string;
  cal: Calendar;
  save: (v: Change) => void;
  busy: boolean;
}) {
  const url = base + "/calendars/" + cal.code + "/slots";
  const slots = useQuery({
    queryKey: ["services", url],
    queryFn: () => api<Slot[]>(url),
  });
  return (
    <article>
      <strong>
        {cal.title} · {cal.zone}
      </strong>
      <p>
        Команда /wait {cal.code}. Ввод и показ времени в часовом поясе браузера.
      </p>
      {slots.data?.map((s) => (
        <div className="desk-line" key={s.starts_at}>
          <span>
            {date(s.starts_at)} ·{" "}
            {s.state === "booked"
              ? "Забронировано"
              : s.state === "offered"
                ? "Предложено"
                : s.available
                  ? "Свободно"
                  : "Закрыто"}
          </span>
          <button
            className={secondary}
            disabled={busy || s.state === "booked"}
            onClick={() =>
              save({
                url,
                body: { starts_at: s.starts_at, available: !s.available },
              })
            }
          >
            {s.available ? "Закрыть окно" : "Открыть окно"}
          </button>
        </div>
      ))}
      <Feedback error={slots.error} />
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save({
            url,
            body: {
              starts_at: new Date(
                String(new FormData(e.currentTarget).get("time")),
              ).toISOString(),
              available: true,
            },
          });
        }}
      >
        <input
          className="control"
          required
          type="datetime-local"
          name="time"
          aria-label="Начало приёма"
        />
        <button className={secondary} disabled={busy}>
          Открыть запись
        </button>
      </form>
    </article>
  );
}
type Incident = {
  id: string;
  title: string;
  details: string;
  resolution: string;
  next_update: string;
};
const code = (
  <input
    name="code"
    required
    placeholder="Код латиницей"
    pattern="[a-z0-9][a-z0-9_\-]{0,31}"
    maxLength={32}
    className="control"
  />
);
const title = (
  <input
    name="title"
    required
    placeholder="Название"
    className="control"
    maxLength={120}
  />
);
const keywords = (
  <input
    name="keywords"
    required
    placeholder="Ключевые фразы через запятую"
    className="control"
  />
);
const words = (s: string) =>
  s
    .split(",")
    .map((v) => v.trim())
    .filter(Boolean);
export default function Services({
  base,
  snapshot,
}: {
  base: string;
  snapshot: Snapshot;
}) {
  const cache = useQueryClient();
  const calendars = useQuery({
    queryKey: ["services", base, "calendars"],
    queryFn: () => api<Calendar[]>(base + "/calendars"),
  });
  const incidents = useQuery({
    queryKey: ["services", base, "incidents"],
    queryFn: () => api<Incident[]>(base + "/incidents"),
  });
  const op = useMutation({
    mutationFn: ({ url, body, create }: Change) =>
      create ? post(url, body) : put(url, body),
    onSuccess: () =>
      Promise.all(
        ["ops", "services"].map((v) =>
          cache.invalidateQueries({ queryKey: [v] }),
        ),
      ),
  });
  const busy = op.isPending;
  function form(el: HTMLFormElement) {
    return Object.fromEntries(new FormData(el)) as Record<string, string>;
  }
  return (
    <>
      <p>
        Изменения применяются к выбранному боту. Повторный код обновляет
        существующую запись.
      </p>
      <Feedback error={op.error || incidents.error || calendars.error} />
      {op.isSuccess && <p role="status">Изменения сохранены</p>}
      <div className="desk-grid">
        <div className="desk-stack">
          <section className="panel desk-box">
            <h2>Инциденты</h2>
            {incidents.data?.map((i) => (
              <article key={i.id}>
                <strong>{i.title}</strong>
                <p>{i.details}</p>
                {i.resolution ? (
                  <p>Решено · {i.resolution}</p>
                ) : (
                  <>
                    <small>Обновить к {date(i.next_update)}</small>
                    <form
                      onSubmit={(e) => {
                        e.preventDefault();
                        op.mutate({
                          url: base + "/incidents/" + i.id + "/resolve",
                          create: true,
                          body: form(e.currentTarget),
                        });
                      }}
                    >
                      <input
                        required
                        name="resolution"
                        className="control"
                        placeholder="Текст уведомления подписчикам"
                      />
                      <label>
                        <input type="checkbox" required /> Подтверждаю отправку
                        подписчикам
                      </label>
                      <button className={secondary} disabled={busy}>
                        Закрыть и уведомить
                      </button>
                    </form>
                  </>
                )}
              </article>
            ))}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const f = form(e.currentTarget);
                op.mutate({
                  url: base + "/incidents",
                  create: true,
                  body: {
                    ...f,
                    keywords: words(f.keywords),
                    next_update: new Date(f.next_update).toISOString(),
                  },
                });
              }}
            >
              {title}
              {keywords}
              <textarea
                name="details"
                required
                className="control"
                placeholder="Что произошло и как действовать"
              />
              <label>
                Когда ждать новостей
                <input
                  type="datetime-local"
                  name="next_update"
                  required
                  className="control"
                />
              </label>
              <button className={secondary} disabled={busy}>
                Опубликовать инцидент
              </button>
            </form>
          </section>
          <section className="panel desk-box">
            <h2>Диагностика</h2>
            <p>
              Если проблема решена, бот завершит проверку. При отрицательном
              ответе он подключит сотрудника.
            </p>
            {snapshot.guides.map((g) => (
              <article key={g.code}>
                <strong>
                  {g.title} · /diagnose {g.code}
                </strong>
                <p>{g.keywords.join(", ")}</p>
              </article>
            ))}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const f = form(e.currentTarget);
                op.mutate({
                  url: base + "/guides/" + f.code,
                  body: {
                    title: f.title,
                    keywords: words(f.keywords),
                    start: "check",
                    steps: {
                      check: {
                        question: f.question,
                        yes: "solved",
                        no: "operator",
                      },
                    },
                  },
                });
              }}
            >
              {code}
              {title}
              {keywords}
              <textarea
                name="question"
                required
                className="control"
                placeholder="После перезапуска проблема решилась?"
              />
              <button className={secondary} disabled={busy}>
                Сохранить проверку
              </button>
            </form>
          </section>
        </div>
        <div className="desk-stack">
          <section className="panel desk-box">
            <h2>Филиалы</h2>
            {snapshot.branches.map((b) => (
              <article key={b.code}>
                <strong>
                  {b.title} · {b.code}
                </strong>
                <p>
                  {b.address} · {b.hours}
                </p>
              </article>
            ))}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const { code, ...body } = form(e.currentTarget);
                op.mutate({ url: base + "/branches/" + code, body });
              }}
            >
              {code}
              {title}
              <input
                name="address"
                required
                className="control"
                placeholder="Адрес"
              />
              <input
                required
                className="control"
                name="hours"
                placeholder="Часы работы"
              />
              <button className={secondary} disabled={busy}>
                Сохранить филиал
              </button>
            </form>
          </section>
          <section className="panel desk-box">
            <h2>Расписание и запись</h2>
            <small>
              Открытие окна может отправить приглашение клиенту из листа
              ожидания.
            </small>
            {calendars.data?.map((c) => (
              <Slots
                key={c.code}
                base={base}
                cal={c}
                save={op.mutate}
                busy={busy}
              />
            ))}
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const { code, ...body } = form(e.currentTarget);
                op.mutate({ url: base + "/calendars/" + code, body });
              }}
            >
              {code}
              {title}
              <input
                required
                className="control"
                name="zone"
                aria-label="Часовой пояс"
                defaultValue="Europe/Moscow"
              />
              <button className={secondary} disabled={busy}>
                Сохранить расписание
              </button>
            </form>
          </section>
        </div>
      </div>
    </>
  );
}
