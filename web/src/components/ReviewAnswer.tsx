"use client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { post } from "../api/client";

export const categories: Record<string, string> = {
  fact: "Неверный факт",
  condition: "Пропущено условие",
  missing: "Не найден документ",
  extra: "Лишняя передача",
  needed: "Нужен оператор",
  other: "Другое",
};

export default function ReviewAnswer({
  bot,
  conversation,
  message,
}: {
  bot: string;
  conversation: string;
  message: number;
}) {
  const cache = useQueryClient();
  const send = useMutation({
    mutationFn: ({ path, values }: { path: string; values: FormData }) =>
      post("/support/" + bot + "/" + path, {
        ...Object.fromEntries(values),
        conversation,
        message,
      }),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["pilot"] }),
  });
  return (
    <div className="answer-tools">
      <details>
        <summary>Сообщить об ошибке</summary>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            send.mutate({
              path: "reviews",
              values: new FormData(e.currentTarget),
            });
          }}
        >
          <label>
            Что произошло
            <select className="control" name="category">
              {Object.entries(categories).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </label>
          <label>
            Комментарий
            <textarea name="note" className="control" maxLength={500} />
          </label>
          <label>
            Как лучше ответить
            <textarea name="suggestion" className="control" maxLength={1000} />
          </label>
          <button className="button button-secondary" disabled={send.isPending}>
            Отправить владельцу
          </button>
        </form>
      </details>
      <details>
        <summary>Уточнить тему</summary>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            send.mutate({
              path: "classify",
              values: new FormData(e.currentTarget),
            });
          }}
        >
          <label>
            Тема обращения
            <input
              className="control"
              name="topic"
              placeholder="Например, срок доставки"
              maxLength={80}
            />
          </label>
          <button disabled={send.isPending} className="action-link">
            Сохранить тему
          </button>
        </form>
      </details>
      {send.error && (
        <p role="alert">
          Не удалось сохранить. Уточнять тему можно у новых ответов по базе
          знаний.
        </p>
      )}
      {send.isSuccess && (
        <p role="status">
          {send.variables.path === "reviews"
            ? "Отметка отправлена"
            : "Тема обновлена"}
        </p>
      )}
    </div>
  );
}
