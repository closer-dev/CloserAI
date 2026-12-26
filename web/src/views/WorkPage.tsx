"use client";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, del, post } from "../api/client";
import { useMe } from "../api/auth";
import { Clock3, CheckCheck, ArrowUpRight, Send } from "lucide-react";
import {
  Desk,
  Deadline,
  Feedback,
  type Task,
  put,
  secondary,
  stage,
  date,
} from "./Desk";
type Work = {
  linked: boolean;
  remind: number;
  tasks: Task[];
  returns: {
    number: number;
    stage: string;
    conversation_id: string;
    order_number: string;
    due_at: string;
    name: string;
  }[];
  followup: {
    id: string;
    summary: string;
    category: string;
    sentiment: string;
  }[];
};
type Wait = {
  conversation_id: string;
  question: string;
  note: string;
  started_at: string;
  due_at: string;
  overdue: boolean;
};
function Open({ id }: { id: string }) {
  return (
    <a className="desk-link" href={"/?chat=" + id}>
      Открыть <ArrowUpRight size={16} />
    </a>
  );
}
function Board({ bot }: { bot: string }) {
  const base = "/support/" + bot,
    cache = useQueryClient(),
    me = useMe(),
    [late, filter] = useState(false);
  const work = useQuery({
    queryKey: ["work", bot],
    queryFn: () => api<Work>(base + "/work"),
    refetchInterval: 15000,
  });
  const queue = useQuery({
    queryKey: ["queue", bot],
    queryFn: () => api<Wait[]>(base + "/queue"),
    refetchInterval: 7000,
  });
  const change = useMutation({
    mutationFn: async (op: string) => {
      if (op === "link")
        return (await post<{ url: string }>(base + "/staff/access", {})).url;
      if (op === "off") await del(base + "/staff/access");
      else if (op.startsWith("time/"))
        await put(base + "/desk", { remind_minutes: Number(op.slice(5)) });
      else await post(base + "/tasks/" + op + "/done", {});
      return "";
    },
    onSuccess: () => cache.invalidateQueries({ queryKey: ["work", bot] }),
  });
  const data = work.data,
    q = queue.data ?? [],
    filtered = q.filter((v) => !late || v.overdue),
    overdue = q.filter((v) => v.overdue).length;
  return (
    <>
      <Feedback error={work.error || queue.error || change.error} />
      <div className="desk-stats">
        {[
          ["Ждут ответа", q.length],
          ["Срок прошёл", overdue],
          ["Открытых задач", data?.tasks.length],
          [
            "Возвраты в работе",
            data?.returns.filter(
              (r) => !["closed", "rejected", "cancelled"].includes(r.stage),
            ).length,
          ],
        ].map(([label, n]) => (
          <div key={label} className="panel">
            <span>{label}</span>
            <strong>{n ?? "—"}</strong>
          </div>
        ))}
      </div>
      <div className="desk-grid">
        <div className="desk-stack">
          <section className="panel desk-box">
            <div className="desk-line">
              <h2>
                <Clock3 size={20} /> Ждут специалиста
              </h2>
              <label>
                <input
                  type="checkbox"
                  checked={late}
                  onChange={(e) => filter(e.target.checked)}
                />{" "}
                Просроченные
              </label>
            </div>
            {filtered.map((v) => (
              <article key={v.conversation_id}>
                <div className="desk-line">
                  <strong>{v.question}</strong>
                  <Open id={v.conversation_id} />
                </div>
                <p>{v.note}</p>
                <small>
                  С {date(v.started_at)} · напомнить{" "}
                  <Deadline value={v.due_at} />
                </small>
              </article>
            ))}
            {!filtered.length && (
              <p>
                {queue.isPending
                  ? "Обновляем…"
                  : late
                    ? "Нет просроченных обращений"
                    : "Все обращения разобраны"}
              </p>
            )}
          </section>
          <section className="panel desk-box">
            <h2>Заявки на возврат</h2>
            {data?.returns.map((r) => (
              <article key={r.number}>
                <div className="desk-line">
                  <strong>
                    № {r.number} · заказ {r.order_number}
                  </strong>
                  <Open id={r.conversation_id} />
                </div>
                <p>
                  {stage[r.stage]} · {r.name || "Без ответственного"}{" "}
                  {r.due_at && <Deadline value={r.due_at} />}
                </p>
              </article>
            ))}
            {!data?.returns.length && <p>Новых заявок пока нет</p>}
          </section>
          <section className="panel desk-box">
            <h2>Нужно связаться повторно</h2>
            <small>По оценке закрытых диалогов</small>
            {data?.followup.map((v) => (
              <article key={v.id}>
                <div className="desk-line">
                  <strong>
                    {v.category} · {v.sentiment}
                  </strong>
                  <Open id={v.id} />
                </div>
                <p>{v.summary}</p>
              </article>
            ))}
            {!data?.followup.length && <p>Повторные обращения не требуются</p>}
          </section>
        </div>
        <div className="desk-stack">
          <section className="panel desk-box">
            <h2>
              <CheckCheck size={20} /> Задачи
            </h2>
            {data?.tasks.map((t) => (
              <article key={t.id}>
                <strong>{t.description}</strong>
                <p>
                  {t.name} · <Deadline value={t.due_at} />
                </p>
                <div className="desk-line">
                  <Open id={t.conversation_id} />
                  <button
                    className={secondary}
                    disabled={change.isPending}
                    onClick={() => change.mutate(t.id)}
                  >
                    Выполнено
                  </button>
                </div>
              </article>
            ))}
            {!data?.tasks.length && (
              <p>Назначьте следующий шаг в карточке клиента</p>
            )}
          </section>
          {data && (
            <section className="panel desk-box">
              <h2>
                <Send size={18} /> Уведомления
              </h2>
              <p>
                Напоминания об очереди и ваших задачах в личном чате с ботом.
              </p>
              {change.data && !data.linked ? (
                <a
                  className="desk-link"
                  href={change.data}
                  target="_blank"
                  rel="noreferrer"
                >
                  Подтвердить в Telegram ↗
                </a>
              ) : (
                <button
                  className={secondary}
                  disabled={change.isPending}
                  onClick={() => change.mutate(data.linked ? "off" : "link")}
                >
                  {data.linked ? "Отключить Telegram" : "Привязать Telegram"}
                </button>
              )}
              {me.data?.role === "owner" && (
                <form
                  key={data.remind}
                  onSubmit={(e) => {
                    e.preventDefault();
                    change.mutate(
                      "time/" + new FormData(e.currentTarget).get("n"),
                    );
                  }}
                >
                  <label>
                    Напомнить об очереди через, мин
                    <input
                      className="control"
                      required
                      name="n"
                      type="number"
                      defaultValue={data.remind}
                      min="1"
                      max="1440"
                    />
                  </label>
                  <button className={secondary} disabled={change.isPending}>
                    Сохранить
                  </button>
                </form>
              )}
              {change.isSuccess && !change.data && (
                <p role="status">Изменения сохранены</p>
              )}
            </section>
          )}
        </div>
      </div>
    </>
  );
}
export default function WorkPage() {
  return (
    <Desk title="Очередь" subtitle="Обращения, задачи и сроки по каждому боту">
      {(bot) => <Board bot={bot} />}
    </Desk>
  );
}
