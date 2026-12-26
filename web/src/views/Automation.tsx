"use client";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { api, post } from "../api/client";
import { date, Feedback, put } from "./Desk";
import ConfirmAction from "../components/ConfirmAction";
type Data = {
  learning: boolean;
  alerts: boolean;
  checked: string;
  last_scan: string;
  labels: Record<string, string>;
  signals: { id: number; kind: string; body: string; created_at: string }[];
  topics: {
    topic: string;
    question: string;
    answer: string;
    votes: number;
    state: string;
    published_at: string;
    removed_at: string;
  }[];
  progress: { topic: string; votes: number; conflict: boolean }[];
};
export default function Automation({
  bot,
  learning = false,
}: {
  bot: string;
  learning?: boolean;
}) {
  const base = "/support/" + bot,
    path = base + "/automation",
    cache = useQueryClient();
  const query = useQuery({
    queryKey: ["automation", bot],
    queryFn: () => api<Data>(path),
    refetchInterval: 30000,
  });
  const save = useMutation({
    mutationFn: (change: { alerts?: boolean; learning?: boolean } | string) =>
      typeof change === "string"
        ? post(base + "/faq/" + change + "/withdraw", {})
        : put(path, change),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["automation", bot] }),
  });
  const v = query.data;
  if (!v)
    return query.error ? <Feedback error={query.error} /> : <p>Загружаем…</p>;
  const notices = v.signals.filter(
    (x) => x.kind === (learning ? "learning" : "health"),
  );
  return (
    <section className="desk-box panel">
      <div className="desk-line">
        <h2>{learning ? "Самообучение" : "Мониторинг"}</h2>
        <small>
          {learning
            ? v.last_scan
              ? "Последняя обработка · " + date(v.last_scan)
              : "Ещё нет обработок"
            : v.checked
              ? "Проверка · " + date(v.checked)
              : "Ждём первую проверку"}
        </small>
      </div>
      {learning ? (
        <>
          <p>
            Публикуем общий факт, когда за 30 дней пять разных клиентов Telegram
            получили одинаковый по смыслу ответ сотрудника. Берём только
            распознанные факты из списка. Разные ответы приостанавливают
            публикацию.
          </p>
          <label>
            <input
              type="checkbox"
              checked={v.learning}
              disabled={save.isPending}
              onChange={(e) => save.mutate({ learning: e.target.checked })}
            />{" "}
            Учиться на новых ответах команды
          </label>
          <small>
            При отключении накопленные примеры сбрасываются. Опубликованные
            ответы действуют до отмены.
          </small>
          {v.topics.map((x) => (
            <article key={x.topic}>
              <strong>{x.question}</strong>
              <p>{x.answer}</p>
              <small>
                {x.state === "active"
                  ? "Опубликовано"
                  : x.state === "conflict"
                    ? "Приостановлено из-за расхождения"
                    : "Снято"}{" "}
                · {date(x.removed_at || x.published_at)} · клиентов при
                публикации {x.votes}
              </small>
              {x.state !== "withdrawn" && (
                <ConfirmAction
                  title="Снять ответ с публикации?"
                  action="Снять"
                  message="Бот перестанет использовать этот ответ. Автопубликация для темы будет заблокирована."
                  disabled={save.isPending}
                  onConfirm={() => save.mutate(x.topic)}
                >
                  Снять с публикации
                </ConfirmAction>
              )}
            </article>
          ))}
          <h3>Темы за 30 дней</h3>
          {Object.entries(v.labels).map(([k, title]) => {
            const p = v.progress.find((x) => x.topic === k);
            return (
              <div key={k} className="desk-line">
                <span>{title}</span>
                <strong className={p?.conflict ? "desk-warn" : ""}>
                  {p?.conflict ? "Разные ответы · " : ""}
                  {p?.votes || 0} / 5
                </strong>
              </div>
            );
          })}
        </>
      ) : (
        <>
          <p>
            Проверяем сервисы каждые 5 минут. Для API моделей проверяем доступ к
            каталогу без генерации текста. Проверить ответ можно ниже.
          </p>
          {v.checked && Date.now() - Date.parse(v.checked) > 600000 && (
            <p className="desk-warn">
              Данные устарели. Проверьте фоновый процесс.
            </p>
          )}
        </>
      )}
      <label>
        <input
          type="checkbox"
          checked={v.alerts}
          disabled={save.isPending}
          onChange={(e) => save.mutate({ alerts: e.target.checked })}
        />{" "}
        Дублировать события мониторинга и базы знаний в привязанный Telegram
        владельца
      </label>
      <Feedback error={save.error} />
      <details open={notices.length > 0}>
        <summary>Уведомления · {notices.length}</summary>
        {notices.length === 0 && <p>Событий пока нет</p>}
        {notices.map((x) => (
          <article key={x.id}>
            <strong>{x.body}</strong> <small>{date(x.created_at)}</small>
          </article>
        ))}
      </details>
    </section>
  );
}
