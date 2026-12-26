import { useState } from "react";
import { Feedback, date, put, secondary } from "./Desk";
import OrderImport from "./OrderImport";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Database } from "lucide-react";
import { api, post } from "../api/client";
import ConfirmAction from "../components/ConfirmAction";

interface Tool {
  code: string;
  title: string;
  driver: string;
  phrases: string[];
  fields: string[];
  reference: boolean;
  enabled: boolean;
  staff_visible: boolean;
  profile: string;
  selected: number[] | null;
  last_ok?: string;
}

const drivers: Record<string, string> = {
  postgres: "PostgreSQL",
  mysql: "MySQL",
  mariadb: "MariaDB",
  sqlserver: "SQL Server",
  sqlite: "SQLite",
  "1c": "1С",
};

export default function DataTools({ bot }: { bot: string }) {
  const client = useQueryClient();
  const path = `/support/${bot}/tools`;
  const queryKey = ["data-tools", bot];
  const tools = useQuery({ queryKey, queryFn: () => api<Tool[]>(path) });
  const toggle = useMutation({
    mutationFn: (tool: Tool) =>
      api<Tool>(`${path}/${tool.code}`, {
        method: "PUT",
        body: JSON.stringify({ enabled: !tool.enabled }),
      }),
    onSuccess: () => client.invalidateQueries({ queryKey }),
  });

  return (
    <section className="data-tools" aria-label="Инструменты данных">
      <div className="card-heading">
        <span className="summary-icon tone-violet">
          <Database size={20} aria-hidden />
        </span>
        <div>
          <h2>Инструменты данных</h2>
          <p>
            В личном чате бот показывает клиенту только его записи. Доступ
            только для чтения.
          </p>
        </div>
      </div>
      <OrderImport bot={bot} />
      {tools.isPending && <p>Загружаем инструменты…</p>}
      {tools.data?.length === 0 && (
        <p>
          Инструменты пока не настроены. Администратор сервера может подключить
          базу данных или 1С и задать доступные поля.
        </p>
      )}
      {tools.data?.map((tool) => (
        <article className="data-tool" key={tool.code}>
          <div className="flex items-center flex-wrap gap-2">
            <strong>{tool.title}</strong>
            <span>{drivers[tool.driver]}</span>
            <span
              className={`status-pill tone-${tool.enabled ? "green" : "neutral"}`}
            >
              {tool.enabled ? "Включён" : "Выключен"}
            </span>
          </div>
          <p>
            Поля ответа —{" "}
            {(tool.selected ?? tool.fields.map((_, i) => i))
              .map((i) => tool.fields[i])
              .join(", ")}
          </p>
          <p>
            Пример запроса — «{tool.phrases[0]}
            {tool.reference && " A-123"}»
          </p>
          <div className="flex flex-wrap gap-3 justify-between items-center">
            <code>
              /lookup {tool.code}
              {tool.reference && " НОМЕР"}
            </code>
            {tool.enabled && (
              <button
                type="button"
                className="button button-secondary"
                disabled={toggle.isPending}
                onClick={() => toggle.mutate(tool)}
              >
                Отключить доступ
              </button>
            )}
          </div>
          <Wizard
            key={
              tool.profile +
              String(tool.staff_visible) +
              String(tool.selected) +
              String(tool.enabled)
            }
            tool={tool}
            path={path + "/" + tool.code}
            refresh={() => client.invalidateQueries({ queryKey })}
          />
        </article>
      ))}
      {(tools.error || toggle.error) && (
        <p role="alert">{(tools.error || toggle.error)?.message}</p>
      )}
    </section>
  );
}

function Wizard({
  tool,
  path,
  refresh,
}: {
  tool: Tool;
  path: string;
  refresh: () => Promise<void>;
}) {
  const [fields, choose] = useState(
      tool.selected ?? tool.fields.map((_, i) => i),
    ),
    [ref, write] = useState("");
  const [staff_visible, allowStaff] = useState(tool.staff_visible);
  const form = {
    staff_visible,
    profile: tool.profile,
    fields,
    reference: ref.trim(),
  };
  const preview = useMutation({
    mutationFn: () =>
      post<{ outcome: string; result: string }>(path + "/check", form),
    onSuccess: refresh,
  });
  const approve = useMutation({
    mutationFn: () => put(path + "/approve", form),
    onSuccess: refresh,
  });
  const locked = preview.isPending || approve.isPending;
  return (
    <details className="desk-box">
      <summary>Настроить поля и проверить доступ</summary>
      <small>Последнее успешное чтение · {date(tool.last_ok)}</small>
      <fieldset disabled={locked} className="desk-stack">
        <strong>1. Выберите поля для клиента</strong>
        {tool.fields.map((name, i) => (
          <label key={i}>
            <input
              type="checkbox"
              checked={fields.includes(i)}
              onChange={(e) => {
                preview.reset();
                choose(
                  e.target.checked
                    ? [...fields, i]
                    : fields.filter((k) => k !== i),
                );
              }}
            />{" "}
            {name}
          </label>
        ))}
        <label>
          <input
            type="checkbox"
            checked={staff_visible}
            onChange={(e) => allowStaff(e.target.checked)}
          />{" "}
          Показывать эти же поля назначенному оператору в открытом диалоге
        </label>
        <strong>2. Проверьте запись на своём Telegram</strong>
        <p>
          Привяжите аккаунт в разделе «Очередь». Доступны только ваши данные.
          Результат не сохраняется в истории.
        </p>
        {tool.reference && (
          <input
            className="control"
            placeholder="Номер тестового заказа"
            value={ref}
            maxLength={48}
            onChange={(e) => {
              preview.reset();
              write(e.target.value);
            }}
          />
        )}
        <button
          type="button"
          className={secondary}
          disabled={!fields.length || (tool.reference && !ref.trim())}
          onClick={() => preview.mutate()}
        >
          Проверить источник
        </button>
        {preview.data && (
          <p className="desk-pre">
            {preview.data.outcome === "ok"
              ? preview.data.result
              : preview.data.outcome === "missing"
                ? "Не найдена единственная запись для вашего Telegram."
                : "Источник не ответил"}
          </p>
        )}
        <ConfirmAction
          title="Подтвердить разрешённые поля?"
          action="Разрешить чтение"
          disabled={!fields.length || locked}
          onConfirm={() => approve.mutate()}
          message={
            (staff_visible
              ? "Данные увидят клиент и назначенный специалист. "
              : "Данные увидит только клиент. ") +
            "Выбраны поля — " +
            fields.map((k) => tool.fields[k]).join(", ")
          }
        >
          3. Разрешить чтение
        </ConfirmAction>
      </fieldset>
      <Feedback error={preview.error || approve.error} />
    </details>
  );
}
