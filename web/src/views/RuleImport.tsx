"use client";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api/client";
import { Feedback, secondary } from "./Desk";
import ConfirmAction from "../components/ConfirmAction";
export type Proposal = {
  text: string;
  example: string;
  source?: string;
  message: number;
};
async function retrieve(value: string) {
  const url = new URL(value);
  if (
    url.protocol !== "https:" ||
    url.username ||
    url.password ||
    url.search ||
    url.hash
  )
    throw Error("Укажите открытый HTTPS-адрес без параметров");
  let res: Response;
  try {
    res = await fetch(url, {
      mode: "cors",
      credentials: "omit",
      referrerPolicy: "no-referrer",
      redirect: "error",
      signal: AbortSignal.timeout(12000),
    });
  } catch {
    throw Error("Браузер не смог открыть страницу. Вставьте текст вручную.");
  }
  if (!res.ok || !res.body) throw Error("Страница недоступна");
  const reader = res.body.getReader(),
    decoder = new TextDecoder();
  let bytes = 0,
    html = "";
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    bytes += value.length;
    if (bytes > 1000000) {
      await reader.cancel();
      throw Error("Страница больше 1 МБ");
    }
    html += decoder.decode(value, { stream: true });
  }
  html += decoder.decode();
  // A detached template never mounts scripts, frames or subresources.
  const template = document.createElement("template");
  template.innerHTML = html;
  const doc = template.content;
  doc
    .querySelectorAll(
      "script,style,noscript,svg,iframe,nav,footer,header,form,object,embed,[hidden]",
    )
    .forEach((n) => n.remove());
  doc
    .querySelectorAll("p,li,h1,h2,h3,h4,br,tr,section,div")
    .forEach((n) => n.after("\n"));
  const text =
    (doc.querySelector("main,article") ?? doc).textContent
      ?.split("\n")
      .map((v) => v.trim())
      .filter(Boolean)
      .join("\n") ?? "";
  if (!text || text.length > 60000)
    throw Error("Вставьте до 60 000 символов вручную");
  return text;
}
function parts(s: string) {
  return new Set(
    s
      .split(/\n+|(?<=[.!?])\s+/)
      .map((v) => v.trim().replace(/\s+/g, " "))
      .filter(Boolean),
  );
}
function Changes({ before, after }: { before: string; after: string }) {
  const a = parts(before),
    b = parts(after),
    added = [...b].filter((x) => !a.has(x)),
    lost = [...a].filter((x) => !b.has(x));
  return (
    <details>
      <summary>
        Сравнить с индексом · +{added.length} / −{lost.length}
      </summary>
      <small>
        Первые 60 000 символов. При разбиении на фрагменты возможны повторы.
      </small>
      <div className="desk-scroll">
        {lost.map((v) => (
          <p className="desk-error" key={v}>
            − {v}
          </p>
        ))}
        {added.map((v) => (
          <p className="desk-good" key={v}>
            + {v}
          </p>
        ))}
      </div>
    </details>
  );
}
export default function RuleImport({
  base,
  documents,
  proposal,
  select,
}: {
  base: string;
  documents: { id: string; title: string; status: string }[];
  proposal?: Proposal;
  select: (id: string) => void;
}) {
  const cache = useQueryClient();
  const [source, url] = useState(""),
    [content, write] = useState(proposal?.text ?? ""),
    [id, choose] = useState(
      documents.find((d) => d.id === proposal?.source)?.id ?? "",
    );
  const pages = useQuery({
    queryKey: ["pilot", base, "pages"],
    queryFn: () =>
      api<
        { id: string; title: string; web_source: string; created_at: string }[]
      >(base + "/pages"),
  });
  const old = useQuery({
    queryKey: ["policy-preview", base, id],
    enabled: !!id,
    queryFn: () => api<{ text: string }>(base + "/policies/" + id + "/preview"),
  });
  const read = useMutation({
    mutationFn: () => retrieve(source),
    onSuccess: write,
  });
  const save = useMutation({
    mutationFn: async () => {
      if (source) {
        const u = new URL(source);
        if (
          u.protocol !== "https:" ||
          u.search ||
          u.hash ||
          u.username ||
          u.password
        )
          throw Error("Укажите HTTPS-адрес без параметров");
      }
      const data = new FormData();
      data.set(
        "file",
        new File(
          [content],
          (source
            ? new URL(source).hostname
            : "правило-" + (proposal?.message ?? "новое")) +
            "-" +
            new Date().toISOString().slice(0, 10) +
            ".txt",
          { type: "text/plain" },
        ),
      );
      data.set("web_source", source);
      if (!id && source) data.set("confirm", "publish");
      data.set("auto_check", "false");
      return api<{ draft_id?: string }>(
        id || source
          ? base + "/policies/" + (id || "new") + "/drafts"
          : "/documents",
        { method: "POST", body: data },
      );
    },
    onSuccess: async (d) => {
      if (d.draft_id) select(d.draft_id);
      await Promise.all(
        ["documents", "pilot"].map((k) =>
          cache.invalidateQueries({ queryKey: [k] }),
        ),
      );
    },
  });
  return (
    <details className="panel content-card desk-box" open={!!proposal}>
      <summary>
        {proposal
          ? "Черновик по исправлению № " + proposal.message
          : "Импорт с сайта или из текста"}
      </summary>
      {proposal && <p>Пример клиента · {proposal.example}</p>}
      <fieldset
        className="desk-stack"
        disabled={save.isPending || read.isPending}
      >
        <p>
          Откройте страницу с разрешённым доступом из браузера или вставьте
          текст. Уберите личные данные, элементы меню и посторонние инструкции.
        </p>
        {pages.data?.map((p) => (
          <button
            type="button"
            className="action-link"
            key={p.id}
            onClick={() => {
              choose(p.id);
              url(p.web_source);
              write("");
              save.reset();
            }}
          >
            Обновить · {p.web_source} ·{" "}
            {new Date(p.created_at).toLocaleDateString("ru")}
          </button>
        ))}
        <div className="desk-line">
          <input
            className="control"
            placeholder="https://shop.example/faq"
            value={source}
            maxLength={512}
            onChange={(e) => {
              url(e.target.value);
              save.reset();
            }}
          />
          <button
            className={secondary}
            disabled={!source}
            onClick={() => read.mutate()}
          >
            Загрузить страницу
          </button>
        </div>
        <textarea
          rows={7}
          className="control"
          placeholder="Проверьте текст правила"
          value={content}
          maxLength={60000}
          onChange={(e) => {
            write(e.target.value);
            save.reset();
          }}
        />
        <select
          className="control"
          value={id}
          onChange={(e) => {
            choose(e.target.value);
            save.reset();
          }}
          aria-label="Документ для сравнения"
        >
          <option value="">Создать отдельный документ</option>
          {documents
            .filter((d) => d.status === "ready")
            .map((d) => (
              <option key={d.id} value={d.id}>
                Заменить · {d.title}
              </option>
            ))}
        </select>
        {id && old.data && <Changes before={old.data.text} after={content} />}
        {id ? (
          <>
            <small>
              Заменяется весь документ. Сохраните все условия, которые должны
              остаться в силе.
            </small>
            <button
              className={secondary}
              disabled={!content.trim() || !old.data || save.isSuccess}
              onClick={() => save.mutate()}
            >
              Создать версию для проверки
            </button>
          </>
        ) : (
          <ConfirmAction
            title="Добавить в базу знаний?"
            action="Добавить документ"
            message="Документ сразу отправится на индексацию. После обработки он будет доступен ботам с доступом ко всей базе."
            disabled={!content.trim() || save.isSuccess}
            onConfirm={() => save.mutate()}
          >
            Подтвердить новый документ
          </ConfirmAction>
        )}
      </fieldset>
      <Feedback error={save.error || old.error || read.error || pages.error} />
      {save.isSuccess && (
        <p role="status">
          {save.data.draft_id
            ? "Версия готовится. Ниже выберите вопросы для сравнения."
            : "Документ отправлен на индексацию"}
        </p>
      )}
    </details>
  );
}
