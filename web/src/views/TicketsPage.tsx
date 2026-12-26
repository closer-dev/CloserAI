"use client";
import { useState } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus, Inbox, ArrowUpRight } from "lucide-react";
import { api, post } from "../api/client";
import {
  Desk,
  Deadline,
  Feedback,
  put,
  secondary,
  primary,
  date,
} from "./Desk";
const states: Record<string, string> = {
  new: "Новая",
  working: "В работе",
  waiting: "Ждём ответа",
  resolved: "Решена",
  closed: "Закрыта",
};
const priorities: Record<string, string> = {
  normal: "Обычный",
  high: "Высокий",
  urgent: "Срочный",
};
type Person = { id: string; name: string };
type Ticket = {
  number: number;
  version: number;
  title: string;
  details: string;
  conversation_id?: string;
  category: string;
  state: string;
  priority: string;
  assignee?: string;
  name: string;
  first_name: string;
  due_at: string;
  created_at: string;
  events: {
    actor_name: string;
    assigned_name: string;
    state: string;
    priority: string;
    note: string;
    created_at: string;
    due_at: string;
    version: number;
  }[];
};
function options(labels: Record<string, string>) {
  return Object.entries(labels).map(([v, n]) => (
    <option key={v} value={v}>
      {n}
    </option>
  ));
}
function localTime(v?: string) {
  if (!v) return "";
  const d = new Date(v);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
}
const param = (key: string) =>
  typeof location === "undefined"
    ? ""
    : new URLSearchParams(location.search).get(key) || "";
function Registry({ bot }: { bot: string }) {
  const base = "/support/" + bot + "/tickets",
    cache = useQueryClient();
  const link = param("bot") === bot;
  const [number, pick] = useState(link ? Number(param("ticket")) || 0 : 0),
    [creating, compose] = useState(link && !!param("chat"));
  const [state, filter] = useState("open"),
    [mine, my] = useState(false),
    [late, overdue] = useState(false),
    [q, search] = useState(""),
    [pages, page] = useState<number[]>([]);
  const [chat, attach] = useState(link ? param("chat") : "");
  const query = new URLSearchParams({
    state,
    mine: mine ? "1" : "0",
    late: late ? "1" : "0",
    q,
    before: String(pages.at(-1) ?? 0),
  });
  const list = useQuery({
    queryKey: ["tickets", bot, query.toString()],
    queryFn: ({ signal }) =>
      api<{ items: Ticket[]; people: Person[] }>(base + "?" + query, {
        signal,
      }),
    refetchInterval: 20000,
  });
  const detail = useQuery({
    queryKey: ["ticket", bot, number],
    queryFn: () => api<Ticket>(base + "/" + number),
    enabled: !creating && number > 0,
    refetchOnWindowFocus: false,
  });
  const ticket = creating ? undefined : detail.data;
  const save = useMutation({
    mutationFn: (form: FormData) => {
      const f = Object.fromEntries(form) as Record<string, string>;
      const changes = {
        ...f,
        due_at: f.due_at ? new Date(f.due_at).toISOString() : null,
        assignee: f.assignee || null,
        version: ticket?.version,
        conversation_id: chat || null,
      };
      return creating
        ? post<{ number: number }>(base, changes)
        : put<{ number: number }>(base + "/" + number, changes);
    },
    onSuccess: async (r) => {
      pick(r.number);
      compose(false);
      attach("");
      await Promise.all(
        ["tickets", "ticket", "card"].map((k) =>
          cache.invalidateQueries({ queryKey: [k] }),
        ),
      );
    },
  });
  function open(n: number) {
    save.reset();
    attach("");
    pick(n);
    compose(n === 0);
    if (matchMedia("(max-width:1100px)").matches)
      requestAnimationFrame(() =>
        document.querySelector("#editor")?.scrollIntoView(),
      );
  }
  const items = list.data?.items ?? [];
  return (
    <>
      <section className="panel desk-box">
        <div className="desk-line">
          <input
            className="control"
            value={q}
            maxLength={120}
            placeholder="Номер, клиент, тема или текст"
            onChange={(e) => {
              search(e.target.value);
              page([]);
            }}
          />
          <select
            aria-label="Статус заявки"
            className="control"
            value={state}
            onChange={(e) => {
              filter(e.target.value);
              page([]);
            }}
          >
            <option value="open">Все открытые</option>
            <option value="">Все статусы</option>
            {options(states)}
          </select>
          <label>
            <input
              type="checkbox"
              checked={mine}
              onChange={(e) => {
                my(e.target.checked);
                page([]);
              }}
            />{" "}
            Мои
          </label>
          <label>
            <input
              type="checkbox"
              checked={late}
              onChange={(e) => {
                overdue(e.target.checked);
                page([]);
              }}
            />{" "}
            Просрочены
          </label>
          <button
            disabled={save.isPending}
            className={primary}
            onClick={() => open(0)}
          >
            <Plus size={16} />
            Новая заявка
          </button>
        </div>
      </section>
      <div className="desk-grid">
        <section className="panel desk-box">
          <h2>
            <Inbox size={20} /> Обращения
          </h2>
          <Feedback error={list.error} />
          {!items.length && (
            <p>
              {list.isPending
                ? "Загружаем…"
                : "Нет заявок по выбранным условиям"}
            </p>
          )}
          {items.slice(0, 50).map((t) => (
            <article key={t.number}>
              <button
                className="ticket-row"
                aria-pressed={!creating && t.number === number}
                disabled={save.isPending}
                onClick={() => open(t.number)}
              >
                <div className="desk-line">
                  <strong>
                    № {t.number} · {t.title}
                  </strong>
                  <span
                    className={
                      "status-pill tone-" +
                      (t.priority === "urgent"
                        ? "red"
                        : t.state === "resolved"
                          ? "green"
                          : "blue")
                    }
                  >
                    {states[t.state]}
                  </span>
                </div>
                <p>
                  {t.category} · {priorities[t.priority]} ·{" "}
                  {t.name || "Без исполнителя"}{" "}
                  {t.first_name && "· " + t.first_name}
                </p>
                <small>
                  {date(t.created_at)}{" "}
                  {t.due_at && !["resolved", "closed"].includes(t.state) && (
                    <>
                      {" "}
                      · до <Deadline value={t.due_at} />
                    </>
                  )}
                </small>
              </button>
            </article>
          ))}
          <div className="desk-line">
            {pages.length > 0 && (
              <button
                className={secondary}
                onClick={() => page(pages.slice(0, -1))}
              >
                Назад
              </button>
            )}
            {items.length > 50 && (
              <button
                className={secondary}
                onClick={() => page([...pages, items[49].number])}
              >
                Дальше
              </button>
            )}
          </div>
        </section>
        <section id="editor" className="panel desk-box">
          <Feedback error={detail.error || save.error} />
          {save.isSuccess && (
            <p role="status" className="desk-good">
              Заявка № {save.data.number} сохранена
            </p>
          )}
          {save.error && ticket && (
            <button
              className={secondary}
              onClick={() => {
                save.reset();
                void detail.refetch();
              }}
            >
              Обновить заявку
            </button>
          )}
          {creating || ticket ? (
            <>
              <h2>
                {ticket
                  ? "№ " + ticket.number + " · " + ticket.title
                  : "Новая заявка"}
              </h2>
              {ticket && (
                <>
                  <small>
                    {ticket.category} · {date(ticket.created_at)}
                  </small>
                  <p className="desk-pre">{ticket.details || "Без описания"}</p>
                </>
              )}
              {(ticket?.conversation_id || chat) && (
                <a
                  className="desk-link"
                  href={"/?chat=" + (ticket?.conversation_id || chat)}
                >
                  Перейти к диалогу <ArrowUpRight size={16} />
                </a>
              )}
              <form
                key={ticket ? ticket.number + "-" + ticket.version : "new"}
                onSubmit={(e) => {
                  e.preventDefault();
                  save.mutate(new FormData(e.currentTarget));
                }}
              >
                {ticket ? (
                  <label>
                    Этап
                    <select
                      name="state"
                      className="control"
                      defaultValue={ticket.state}
                    >
                      {options(states)}
                    </select>
                  </label>
                ) : (
                  <>
                    <label>
                      Тема
                      <input
                        name="title"
                        className="control"
                        required
                        maxLength={160}
                        placeholder="Например, уточнить сроки ремонта"
                      />
                    </label>
                    <label>
                      Категория
                      <input
                        className="control"
                        name="category"
                        required
                        defaultValue="Консультация"
                        maxLength={50}
                        list="ticket-categories"
                      />
                    </label>
                    <datalist id="ticket-categories">
                      {[
                        "Доставка",
                        "Оплата",
                        "Ремонт",
                        "Жалоба",
                        "Консультация",
                        "Другое",
                      ].map((v) => (
                        <option key={v}>{v}</option>
                      ))}
                    </datalist>
                    <label>
                      Описание
                      <textarea
                        className="control"
                        rows={3}
                        name="details"
                        maxLength={3000}
                      />
                    </label>
                  </>
                )}
                <label>
                  Приоритет
                  <select
                    className="control"
                    name="priority"
                    defaultValue={ticket?.priority ?? "normal"}
                  >
                    {options(priorities)}
                  </select>
                </label>
                <label>
                  Ответственный
                  <select
                    className="control"
                    name="assignee"
                    defaultValue={ticket?.assignee || ""}
                  >
                    <option value="">Не назначен</option>
                    {list.data?.people.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                </label>
                <label>
                  Срок
                  <input
                    className="control"
                    type="datetime-local"
                    name="due_at"
                    defaultValue={localTime(ticket?.due_at)}
                  />
                </label>
                {ticket && (
                  <label>
                    Внутренний комментарий
                    <textarea
                      className="control"
                      maxLength={1200}
                      name="note"
                      placeholder="Для закрытия или решения укажите результат"
                    />
                  </label>
                )}
                <button
                  className={primary}
                  disabled={save.isPending || !list.data}
                >
                  {creating ? "Создать заявку" : "Сохранить изменения"}
                </button>
              </form>
              {ticket?.events?.map((e) => (
                <article key={e.version}>
                  <strong>
                    {states[e.state]} · {e.actor_name || "Сотрудник"}
                  </strong>
                  <p>{e.note}</p>
                  <small>
                    {date(e.created_at)} · {priorities[e.priority]} ·{" "}
                    {e.assigned_name || "Без исполнителя"} · срок{" "}
                    {date(e.due_at)}
                  </small>
                </article>
              ))}
            </>
          ) : (
            <p>
              {number
                ? "Открываем заявку…"
                : "Выберите заявку слева или создайте новую из карточки клиента. Возвраты доступны в очереди."}
            </p>
          )}
        </section>
      </div>
    </>
  );
}
export default function TicketsPage() {
  return (
    <Desk title="Заявки" subtitle="Обращения команды, ответственные и сроки">
      {(bot) => <Registry bot={bot} />}
    </Desk>
  );
}
