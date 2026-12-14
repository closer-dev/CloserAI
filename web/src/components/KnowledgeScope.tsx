"use client";

import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, post } from "../api/client";
import ConfirmAction from "./ConfirmAction";

export type Library = { dedicated: boolean; documents: string[] };
type Doc = { id: string; title: string; status: string };
export function useScope(tenant: string, bot: string) {
  return useQuery({
    queryKey: ["pilot", tenant, bot, "scope"],
    enabled: !!bot,
    queryFn: ({ signal }) =>
      api<Library>("/support/" + bot + "/scope", { signal }),
  });
}

export default function KnowledgeScope({
  tenant,
  bot,
  documents,
  value,
}: {
  tenant: string;
  bot: string;
  documents: Doc[];
  value: Library;
}) {
  const [dedicated, setDedicated] = useState(value.dedicated);
  const [selected, setSelected] = useState(value.documents);
  const cache = useQueryClient();
  const save = useMutation({
    mutationFn: () =>
      post("/support/" + bot + "/scope", {
        dedicated,
        documents: dedicated ? selected : [],
      }),
    onSuccess: () =>
      Promise.all([
        cache.invalidateQueries({ queryKey: ["pilot", tenant, bot] }),
        cache.invalidateQueries({ queryKey: ["conversation"] }),
      ]),
  });
  return (
    <section className="panel content-card">
      <h2>Какие документы видит бот</h2>
      <p>
        Личные файлы Telegram всегда остаются у отправителя. В группах
        дополнительно действует разрешение на публикацию.
      </p>
      <label className="pilot-check">
        <input
          type="radio"
          name="mode"
          checked={!dedicated}
          onChange={() => setDedicated(false)}
        />
        Общая база компании, включая будущие документы
      </label>
      <label className="pilot-check">
        <input
          type="radio"
          name="mode"
          checked={dedicated}
          onChange={() => setDedicated(true)}
        />
        Только выбранные документы
      </label>
      {dedicated && (
        <>
          <p>
            {selected.length
              ? "Выбрано · " + selected.length
              : "Ничего не выбрано. Бот не будет отвечать по документам компании."}
          </p>
          {documents
            .filter((d) => d.status === "ready")
            .map((d) => (
              <label key={d.id} className="pilot-check">
                <input
                  type="checkbox"
                  checked={selected.includes(d.id)}
                  onChange={(e) =>
                    setSelected(
                      e.target.checked
                        ? [...selected, d.id]
                        : selected.filter((x) => x !== d.id),
                    )
                  }
                />
                {d.title}
              </label>
            ))}
        </>
      )}
      <ConfirmAction
        title="Изменить доступ бота?"
        message={
          dedicated
            ? "Останутся только выбранные документы. Пустой набор отключает поиск по компании."
            : "Боту станут доступны все общие документы компании."
        }
        action="Применить"
        onConfirm={() => save.mutate()}
        disabled={save.isPending}
      >
        Сохранить доступ
      </ConfirmAction>
      {save.error && <p className="error">{save.error.message}</p>}
      {save.isSuccess && <p role="status">Доступ сохранён</p>}
    </section>
  );
}
