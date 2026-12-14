import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Database } from "lucide-react";
import { api } from "../api/client";
import ConfirmAction from "../components/ConfirmAction";

interface Tool {
  code: string;
  title: string;
  driver: string;
  phrases: string[];
  fields: string[];
  reference: boolean;
  enabled: boolean;
}

const drivers: Record<string, string> = {
  postgres: "PostgreSQL", mysql: "MySQL", mariadb: "MariaDB",
  sqlserver: "SQL Server", sqlite: "SQLite", "1c": "1С",
};

export default function DataTools({ bot }: { bot: string }) {
  const client = useQueryClient();
  const path = `/support/${bot}/tools`;
  const queryKey = ["data-tools", bot];
  const tools = useQuery({ queryKey, queryFn: () => api<Tool[]>(path) });
  const toggle = useMutation({
    mutationFn: (tool: Tool) => api<Tool>(`${path}/${tool.code}`, {
      method: "PUT",
      body: JSON.stringify({ enabled: !tool.enabled }),
    }),
    onSuccess: () => client.invalidateQueries({ queryKey }),
  });

  return (
    <section className="data-tools" aria-label="Инструменты данных">
      <div className="card-heading">
        <span className="summary-icon tone-violet"><Database size={20} aria-hidden /></span>
        <div>
          <h2>Инструменты данных</h2>
          <p>В личном чате бот показывает клиенту только его записи. Доступ только для чтения.</p>
        </div>
      </div>
      {tools.isPending && <p>Загружаем инструменты…</p>}
      {tools.data?.length === 0 && (
        <p>Инструменты пока не настроены. Администратор сервера может подключить базу данных или 1С и задать доступные поля.</p>
      )}
      {tools.data?.map((tool) => (
        <article className="data-tool" key={tool.code}>
          <div className="flex items-center flex-wrap gap-2">
            <strong>{tool.title}</strong>
            <span>{drivers[tool.driver]}</span>
            <span className={`status-pill tone-${tool.enabled ? "green" : "neutral"}`}>
              {tool.enabled ? "Включён" : "Выключен"}
            </span>
          </div>
          <p>Поля ответа — {tool.fields.join(", ")}</p>
          <p>Пример запроса — «{tool.phrases[0]}{tool.reference && " A-123"}»</p>
          <div className="flex flex-wrap gap-3 justify-between items-center">
            <code>/lookup {tool.code}{tool.reference && " НОМЕР"}</code>
            {tool.enabled ? (
              <button type="button" className="button button-secondary" disabled={toggle.isPending}
                onClick={() => toggle.mutate(tool)}>Отключить доступ</button>
            ) : (
              <ConfirmAction title={`Включить «${tool.title}»?`} action="Разрешить чтение"
                disabled={toggle.isPending} onConfirm={() => toggle.mutate(tool)}
                message={`Клиент сможет запросить свои данные в Telegram. В ответ войдут поля «${tool.fields.join("», «")}».`}>
                Включить доступ
              </ConfirmAction>
            )}
          </div>
        </article>
      ))}
      {(tools.error || toggle.error) && <p role="alert">{(tools.error || toggle.error)?.message}</p>}
    </section>
  );
}
