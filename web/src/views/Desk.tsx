"use client";
import { useState, type ReactNode } from "react";
import { useBots } from "../api/bots";
import { api } from "../api/client";
export const put = <T,>(path: string, body: unknown) =>
  api<T>(path, { method: "PUT", body: JSON.stringify(body) });
export const date = (v?: string | null) =>
  v
    ? new Date(v).toLocaleString("ru-RU", {
        day: "2-digit",
        month: "short",
        hour: "2-digit",
        minute: "2-digit",
      })
    : "—";
export const primary = "button button-primary",
  secondary = "button button-secondary";
export const stage: Record<string, string> = {
  new: "Новая",
  review: "На проверке",
  clarify: "Нужно уточнение",
  approved: "Одобрена",
  waiting: "Ожидается товар",
  received: "Товар принят",
  paid: "Возврат денег подтверждён",
  closed: "Закрыта",
  rejected: "Отказано",
  cancelled: "Отменена",
};
export type Task = {
  id: string;
  description: string;
  due_at: string;
  name: string;
  conversation_id: string;
};
export function Feedback({ error }: { error?: Error | null }) {
  return error ? (
    <p className="desk-error" role="alert">
      {error.message}
    </p>
  ) : null;
}
export function Desk({
  title,
  subtitle,
  children,
}: {
  title: string;
  subtitle: string;
  children: (bot: string) => ReactNode;
}) {
  const bots = useBots(),
    [id, choose] = useState(() =>
      typeof location === "undefined"
        ? ""
        : new URLSearchParams(location.search).get("bot") || "",
    );
  const bot = bots.data?.find((b) => b.id === id) ?? bots.data?.[0];
  return (
    <main className="page-wrap desk">
      <header className="page-heading">
        <div>
          <h1>{title}</h1>
          <p>{subtitle}</p>
        </div>
        {bot && (
          <select
            className="control"
            aria-label="Бот"
            value={bot.id}
            onChange={(e) => choose(e.target.value)}
          >
            {bots.data?.map((b) => (
              <option key={b.id} value={b.id}>
                @{b.username}
              </option>
            ))}
          </select>
        )}
      </header>
      <Feedback error={bots.error} />
      {bot ? (
        <div key={bot.id} className="desk-stack">
          {children(bot.id)}
        </div>
      ) : (
        !bots.error && (
          <p>
            {bots.isPending
              ? "Загружаем…"
              : "Подключите бота, чтобы начать работу."}
          </p>
        )
      )}
    </main>
  );
}
export function Deadline({ value }: { value: string }) {
  const late = value && Date.parse(value) < Date.now();
  return (
    <span className={late ? "desk-error" : ""}>
      {late ? "Просрочено · " : ""}
      {date(value)}
    </span>
  );
}
