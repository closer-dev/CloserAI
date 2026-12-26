"use client";
import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Send } from "lucide-react";
type Thread = {
  closed: boolean;
  messages: { id: number; sender: string; text: string }[];
};
export default function Widget() {
  const [site, select] = useState(""),
    [ticket, set] = useState(""),
    [text, write] = useState(""),
    end = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const id = new URLSearchParams(location.search).get("id") ?? "";
    select(/^[a-f0-9-]{36}$/.test(id) ? id : "invalid");
    try {
      set(sessionStorage.getItem("closer." + id) || "");
    } catch {
      /* Private iframe */
    }
  }, []);
  function remember(value: string) {
    set(value);
    try {
      sessionStorage.setItem("closer." + site, value);
    } catch {
      /* Keep the ticket in memory */
    }
  }
  async function call<T>(body?: string, signal?: AbortSignal): Promise<T> {
    const res = await fetch("/api/widget/" + site, {
      method: body ? "POST" : "GET",
      headers: { "Content-Type": "application/json", "X-Chat-Ticket": ticket },
      credentials: "omit",
      cache: "no-store",
      body,
      signal,
    });
    if (!res.ok)
      throw new Error(
        res.status === 404
          ? "Ссылка или сеанс недействительны"
          : res.status === 429
            ? "Слишком много сообщений. Попробуйте через минуту."
            : "Нет связи с поддержкой. Попробуйте ещё раз.",
      );
    return res.json();
  }
  const chat = useQuery({
    queryKey: ["visitor", site, ticket],
    queryFn: ({ signal }) => call<Thread>(undefined, signal),
    enabled: !!ticket,
    retry: false,
    refetchInterval: (q) =>
      q.state.data?.closed || q.state.error ? false : 4000,
  });
  const send = useMutation({
    mutationFn: () =>
      call<{ ticket: string }>(JSON.stringify({ text: text.trim() })),
    onSuccess: (d) => {
      write("");
      remember(d.ticket);
      if (ticket) void chat.refetch();
    },
  });
  const last = chat.data?.messages.at(-1)?.id;
  useEffect(() => {
    end.current?.scrollIntoView();
  }, [last]);
  const error = chat.error || send.error;
  return (
    <main className="site-chat">
      <header>
        <strong>Поддержка</strong>
        <small>Сообщения в этом окне видит команда магазина</small>
      </header>
      <section role="log">
        <p>Здравствуйте! Чем помочь?</p>
        {chat.data?.messages.map((m) => (
          <p key={m.id} data-author={m.sender}>
            {m.text}
          </p>
        ))}
        <div ref={end} />
      </section>
      {site === "invalid" && <p role="alert">Откройте ссылку магазина</p>}
      {error && <p role="alert">{error.message}</p>}
      {ticket && (chat.data?.closed || chat.error) && (
        <button
          className="button button-secondary"
          disabled={send.isPending}
          onClick={() => {
            remember("");
            write("");
            send.reset();
          }}
        >
          Начать новый диалог
        </button>
      )}
      {!chat.data?.closed && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!send.isPending && text.trim()) send.mutate();
          }}
        >
          <input
            autoComplete="off"
            disabled={send.isPending}
            className="control"
            value={text}
            onChange={(e) => write(e.target.value)}
            placeholder="Ваш вопрос"
            maxLength={1500}
          />
          <button
            className="button button-primary"
            disabled={
              site === "invalid" || !site || !text.trim() || send.isPending
            }
            aria-label="Отправить"
          >
            <Send size={18} />
          </button>
        </form>
      )}
    </main>
  );
}
