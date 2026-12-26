"use client";
import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { ArrowRight, Plus, X } from "lucide-react";
import { api, post } from "../api/client";
import ConfirmAction from "../components/ConfirmAction";
import { date, Feedback, secondary } from "./Desk";
type Rule = { phrase: string; action: string; answer: string };
type Version = { version: number; rules: Rule[]; published_at: string };
const choices: Record<string, string> = {
  order: "Привязанные заказы",
  booking: "Открыть расписание",
  diagnosis: "Выбрать диагностику",
  reply: "Публичный шаблон",
  staff: "Позвать сотрудника",
};
const presets: Record<string, Rule> = {
  Магазин: { phrase: "Где моя посылка", action: "order", answer: "" },
  "Сервисный центр": {
    phrase: "Нужен ремонт",
    action: "diagnosis",
    answer: "",
  },
  Запись: {
    phrase: "Как записаться",
    action: "booking",
    answer: "",
  },
};
export default function Scenarios({ base }: { base: string }) {
  const path = base + "/flows",
    versions = useQuery({
      queryKey: ["flows", base],
      queryFn: () => api<Version[]>(path),
    });
  const [draft, set] = useState<{ base: number; rules: Rule[] }>(),
    [text, test] = useState("");
  const live = versions.data?.[0],
    rules = draft?.rules ?? live?.rules ?? [];
  const request = useMutation({
    mutationFn: (publish: boolean) =>
      post<Rule & { version?: number }>(path, {
        rules,
        test: text,
        base: draft?.base ?? live?.version ?? 0,
        publish,
      }),
    onSuccess: async (_, publish) => {
      if (publish) {
        await versions.refetch();
        set(undefined);
      }
    },
  });
  function change(next: Rule[]) {
    request.reset();
    set({ rules: next, base: draft?.base ?? live?.version ?? 0 });
  }
  function update(k: number, d: Partial<Rule>) {
    change(rules.map((r, i) => (i === k ? { ...r, ...d } : r)));
  }
  const result = request.data;
  return (
    <section className="panel desk-box">
      <div className="desk-line">
        <h2>Сценарии · {live ? "версия " + live.version : "нет публикаций"}</h2>
        <select
          value=""
          className="control"
          aria-label="Восстановить версию"
          onChange={(e) => {
            const v = versions.data?.find(
              (v) => v.version === Number(e.target.value),
            );
            if (v) change(v.rules);
          }}
        >
          <option value="">Загрузить версию в редактор</option>
          {versions.data?.map((v) => (
            <option key={v.version} value={v.version}>
              № {v.version} · {date(v.published_at)}
            </option>
          ))}
        </select>
      </div>
      <p>
        Точная фраза запускает действие. В Telegram статус доступен после
        привязки заказа. На сайте бот отвечает публичными шаблонами, остальные
        действия передаёт сотруднику.
      </p>
      <div className="desk-line">
        {Object.entries(presets).map(([v, r]) => (
          <button
            key={v}
            disabled={request.isPending}
            className={secondary}
            onClick={() => change([...rules, r])}
          >
            <Plus size={16} />
            {v}
          </button>
        ))}
      </div>
      <fieldset disabled={request.isPending} className="desk-stack">
        {rules.map((r, k) => (
          <article key={k}>
            <div className="desk-line">
              <input
                className="control"
                aria-label="Фраза клиента"
                value={r.phrase}
                maxLength={120}
                onChange={(e) => update(k, { phrase: e.target.value })}
              />
              <ArrowRight size={18} />
              <select
                className="control"
                aria-label="Действие"
                value={r.action}
                onChange={(e) =>
                  update(k, { action: e.target.value, answer: "" })
                }
              >
                {Object.entries(choices).map(([a, v]) => (
                  <option key={a} value={a}>
                    {v}
                  </option>
                ))}
              </select>
              <button
                aria-label="Удалить блок"
                className="icon-button"
                onClick={() => change(rules.filter((_, i) => k !== i))}
              >
                <X size={18} />
              </button>
            </div>
            {r.action === "reply" && (
              <textarea
                value={r.answer}
                className="control"
                maxLength={1500}
                placeholder="Ответ без личных данных"
                onChange={(e) => update(k, { answer: e.target.value })}
              />
            )}
          </article>
        ))}
        <div className="desk-line">
          <input
            className="control"
            placeholder="Пример вопроса"
            value={text}
            onChange={(e) => {
              test(e.target.value);
              request.reset();
            }}
          />
          <button
            className={secondary}
            disabled={!text.trim()}
            onClick={() => request.mutate(false)}
          >
            Проверить
          </button>
          <ConfirmAction
            title="Опубликовать сценарии?"
            disabled={!draft || !versions.data}
            message={
              rules.length
                ? "Набор правил заменит текущую версию во всех подключённых каналах."
                : "Все правила будут отключены."
            }
            action="Опубликовать"
            onConfirm={() => request.mutate(true)}
          >
            Опубликовать
          </ConfirmAction>
        </div>
      </fieldset>
      {result && (
        <p role="status">
          {result.version
            ? "Опубликована версия " + result.version
            : result.answer ||
              choices[result.action] ||
              "Нет совпадения. Останется обычная обработка обращения."}
        </p>
      )}
      <Feedback error={versions.error || request.error} />
    </section>
  );
}
