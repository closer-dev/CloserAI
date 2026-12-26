"use client";
import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { post } from "../api/client";
import ConfirmAction from "../components/ConfirmAction";
import { date, Feedback, put, secondary } from "./Desk";
const sample =
  '<orders updated_at="2026-12-20T08:30:00Z">\n  <order reference="C-155" status="В пути" tracking="RU-917" expected="25 декабря" revision="1"/>\n</orders>';
async function parse(file: File) {
  if (file.size > 500000) throw Error("Файл больше 500 КБ");
  const xml = await file.text();
  if (/<!DOCTYPE|<!ENTITY/i.test(xml))
    throw Error("Внешние определения в XML запрещены");
  const root = new DOMParser().parseFromString(
    xml,
    "application/xml",
  ).documentElement;
  const stamp = root.getAttribute("updated_at") || "";
  if (
    root.nodeName !== "orders" ||
    !root.children.length ||
    root.children.length > 100 ||
    !Number.isFinite(Date.parse(stamp)) ||
    Date.parse(stamp) > Date.now() ||
    !/(Z|[+-]\d\d:\d\d)$/.test(stamp)
  )
    throw Error(
      "Проверьте корневой элемент, дату и количество заказов (1–100)",
    );
  const seen = new Set<string>();
  return Array.from(root.children).map((n) => {
    const field = (k: string) => n.getAttribute(k)?.trim() || "";
    const reference = field("reference"),
      status = field("status"),
      revision = Number(field("revision"));
    if (
      n.nodeName !== "order" ||
      !reference.match(/^[\p{L}\d_-]{1,48}$/u) ||
      seen.has(reference) ||
      !status ||
      !Number.isSafeInteger(revision) ||
      revision < 1 ||
      [status, field("expected"), field("tracking")].some((v) => v.length > 240)
    )
      throw Error(
        "Проверьте уникальность номера, статус и версию заказа " + reference,
      );
    seen.add(reference);
    return {
      reference,
      status,
      revision,
      tracking: field("tracking"),
      expected: field("expected"),
      snapshot_at: new Date(stamp).toISOString(),
    };
  });
}
export default function OrderImport({ bot }: { bot: string }) {
  const path = "/support/" + bot + "/orders/";
  const [ref, write] = useState("");
  const preview = useMutation({ mutationFn: parse });
  const publish = useMutation({
    mutationFn: async () => {
      let count = 0;
      for (const { reference, ...row } of preview.data ?? []) {
        try {
          await put(path + encodeURIComponent(reference), row);
          count++;
        } catch (e) {
          throw Error(
            "Сохранено " +
              count +
              ". Заказ " +
              reference +
              " · " +
              (e as Error).message,
          );
        }
      }
      return count;
    },
  });
  const link = useMutation({
    mutationFn: () =>
      post<{ url: string }>(
        path + encodeURIComponent(ref.trim()) + "/access",
        {},
      ),
  });
  const rows = preview.data;
  return (
    <details className="desk-box">
      <summary>1С · импорт заказов из XML</summary>
      <p>
        До 100 заказов в формате CloserAI. Увеличивайте revision при каждом
        обновлении записи.
      </p>
      <code className="desk-pre">{sample}</code>
      <input
        type="file"
        className="control"
        accept=".xml"
        disabled={publish.isPending || preview.isPending}
        onChange={(e) => {
          const file = e.target.files?.[0];
          publish.reset();
          preview.reset();
          if (file) preview.mutate(file);
        }}
      />
      {rows && (
        <>
          <strong>
            Выгрузка {date(rows[0].snapshot_at)} · записей {rows.length}
          </strong>
          {Date.now() - Date.parse(rows[0].snapshot_at) > 86400000 && (
            <p className="desk-warn">
              Данные старше суток. Сверьте статусы с учётной системой.
            </p>
          )}
          <div className="desk-scroll">
            {rows.map((r) => (
              <p key={r.reference}>
                {r.reference} · {r.status} · {r.tracking} {r.expected} · v
                {r.revision}
              </p>
            ))}
          </div>
          <ConfirmAction
            title="Обновить заказы?"
            action="Импортировать"
            disabled={publish.isPending}
            message="Заказы сохраняются по очереди. При конфликте версии импорт остановится, предыдущие строки сохранятся."
            onConfirm={() => publish.mutate()}
          >
            Подтвердить импорт
          </ConfirmAction>
        </>
      )}
      {publish.isSuccess && (
        <p role="status">Обработано заказов · {publish.data}</p>
      )}
      <h3>Привязка клиента</h3>
      <small>
        Одноразовую ссылку передайте только проверенному владельцу заказа по
        доверенному каналу. Срок действия 30 минут.
      </small>
      <input
        className="control"
        placeholder="Номер непривязанного заказа"
        value={ref}
        disabled={link.isPending}
        onChange={(e) => {
          link.reset();
          write(e.target.value);
        }}
      />
      <button
        type="button"
        className={secondary}
        disabled={link.isPending || !ref.trim()}
        onClick={() => link.mutate()}
      >
        Создать ссылку
      </button>
      {link.data && (
        <input
          readOnly
          className="control"
          value={link.data.url}
          onFocus={(e) => e.target.select()}
        />
      )}
      <Feedback error={link.error || publish.error || preview.error} />
    </details>
  );
}
