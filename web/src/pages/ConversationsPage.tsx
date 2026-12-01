import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe } from "../api/auth";
import { useBots } from "../api/bots";
import { api, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";

const statuses = {
  bot: ["Отвечает бот", "bg-emerald-100 text-emerald-800"],
  waiting_operator: ["Ждёт специалиста", "bg-amber-100 text-amber-900"],
  operator: ["У специалиста", "bg-blue-100 text-blue-800"],
  closed: ["Закрыт", "bg-slate-100 text-slate-700"],
};
const senders = { customer: "Клиент", bot: "Бот", operator: "Специалист", system: "Система" };

interface Conversation {
  id: string;
  bot_id: string;
  username?: string;
  first_name?: string;
  last_name?: string;
  status: keyof typeof statuses;
  assigned_user_id: string | null;
  last_message_at: string;
}

interface Message {
  id: number;
  sender: keyof typeof senders;
  text: string;
  sources?: Source[];
  created_at: string;
}

const date = new Intl.DateTimeFormat("ru", { dateStyle: "short", timeStyle: "short" });
const title = (item: Conversation) => [item.first_name, item.last_name].filter(Boolean).join(" ") || (item.username ? "@" + item.username : "Клиент Telegram");
const control = "rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm";
const action = "rounded-lg border border-slate-200 px-3 py-2 text-sm font-medium hover:bg-slate-50 disabled:opacity-50";

export default function ConversationsPage() {
  const [status, setStatus] = useState("");
  const [bot, setBot] = useState("");
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(1);
  const [selection, select] = useState<Conversation | null>(null);
  const bots = useBots();
  const params = new URLSearchParams({ status, q: search.trim(), page: String(page) });
  if (bot) params.set("bot_id", bot);
  const list = useQuery({
    queryKey: ["conversations", params.toString()],
    queryFn: () => api<{ items: Conversation[]; has_more: boolean }>("/conversations?" + params),
    refetchInterval: 3500,
  });

  return (
    <div className="mx-auto max-w-7xl">
      <h1 className="mb-6 text-3xl font-semibold tracking-tight text-slate-900">Диалоги</h1>
      <div className="grid gap-5 lg:grid-cols-[minmax(250px,2fr)_minmax(0,3fr)]">
        <section aria-label="Список диалогов" className="min-w-0 overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-sm">
          <div className="grid gap-2 border-b border-slate-100 p-4 sm:grid-cols-2">
            <input aria-label="Поиск диалога" placeholder="Имя, ник или сообщение" value={search} onChange={(event) => { setSearch(event.target.value); setPage(1); }} className={control + " sm:col-span-2"} maxLength={200} />
            <select aria-label="Статус" className={control} value={status} onChange={(event) => { setStatus(event.target.value); setPage(1); }}>
              <option value="">Все статусы</option>
              {Object.entries(statuses).map(([value, [label]]) => <option key={value} value={value}>{label}</option>)}
            </select>
            <select aria-label="Бот" className={control} value={bot} onChange={(event) => { setBot(event.target.value); setPage(1); }}>
              <option value="">Все боты</option>
              {bots.data?.map((item) => <option key={item.id} value={item.id}>@{item.username}</option>)}
            </select>
          </div>
          {list.error && <p className="p-4 text-sm text-rose-700" role="alert">{list.error.message}</p>}
          {list.isPending && <p className="p-4 text-sm text-slate-500">Загружаем диалоги…</p>}
          {list.data?.items.length === 0 && <p className="p-4 text-sm text-slate-500">Диалогов по этим фильтрам пока нет.</p>}
          <ul className="divide-y divide-slate-100">
            {list.data?.items.map((item) => (
              <li key={item.id}>
                <button type="button" aria-pressed={selection?.id === item.id} onClick={() => select(item)} className={"grid w-full gap-1 px-4 py-3 text-left hover:bg-slate-50 " + (selection?.id === item.id ? "bg-emerald-50" : "")}>
                  <span className="truncate text-sm font-semibold">{title(item)}</span>
                  <span className="flex flex-wrap items-center justify-between gap-1">
                    <Status value={item.status} />
                    <span className="text-xs text-slate-500">{date.format(new Date(item.last_message_at))}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
          {(page > 1 || list.data?.has_more) && <div className="flex items-center justify-between border-t border-slate-100 p-3">
            <button disabled={page === 1} onClick={() => setPage(page - 1)} className={action}>Назад</button>
            <span className="text-xs text-slate-500">Страница {page}</span>
            <button disabled={!list.data?.has_more} onClick={() => setPage(page + 1)} className={action}>Далее</button>
          </div>}
        </section>

        {selection ? <Chat key={selection.id} selected={selection} /> : (
          <section className="grid min-h-56 place-items-center rounded-2xl border border-dashed border-slate-300 text-sm text-slate-500">
            Выберите диалог, чтобы открыть переписку
          </section>
        )}
      </div>
    </div>
  );
}

function Status({ value }: { value: keyof typeof statuses }) {
  return <span className={"w-fit rounded-full px-2 py-1 text-xs font-medium " + statuses[value][1]}>{statuses[value][0]}</span>;
}

function Chat({ selected }: { selected: Conversation }) {
  const me = useMe();
  const cache = useQueryClient();
  const [text, setText] = useState("");
  const [older, setOlder] = useState<Message[]>([]);
  const path = "/conversations/" + selected.id;
  const chat = useQuery({
    queryKey: ["conversation", selected.id],
    queryFn: () => api<{ conversation: Conversation; messages: Message[] }>(path),
    refetchInterval: 2500,
  });
  const conv = chat.data?.conversation;
  const manage = me.data?.role === "owner" || !conv?.assigned_user_id || conv.assigned_user_id === me.data?.id;
  const refresh = () => Promise.all([
    cache.invalidateQueries({ queryKey: ["conversations"] }),
    cache.invalidateQueries({ queryKey: ["conversation", selected.id] }),
  ]);
  const update = useMutation({
    mutationFn: (command: "take" | "release" | "close") => post<void>(path + "/" + command),
    onSettled: refresh,
  });
  const send = useMutation({
    mutationFn: () => post(path + "/messages", { text: text.trim() }),
    onSuccess: () => setText(""),
    onSettled: refresh,
  });
  const previous = useMutation({
    mutationFn: (before: number) => api<{ messages: Message[] }>(path + "?before=" + before),
    onSuccess: (data) => setOlder((current) => [...data.messages, ...current]),
  });
  const all = new Map([...older, ...(chat.data?.messages ?? [])].map((message) => [message.id, message]));
  const messages = [...all.values()].sort((a, b) => a.id - b.id);
  const canLoadOlder = previous.data ? previous.data.messages.length === 100 : chat.data?.messages.length === 100;

  return (
    <section aria-label="Переписка" className="flex min-w-0 flex-col overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-sm">
      <header className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-100 p-4">
        <div className="min-w-0">
          <h2 className="truncate font-semibold">{title(selected)}</h2>
          {conv && <Status value={conv.status} />}
        </div>
        {conv && conv.status !== "closed" && <div className="flex flex-wrap gap-2">
          {conv.status !== "operator" && <button className={action} disabled={update.isPending} onClick={() => update.mutate("take")}>Взять</button>}
          {manage && conv.status !== "bot" && <button className={action} disabled={update.isPending} onClick={() => update.mutate("release")}>Вернуть боту</button>}
          {manage && <button className={action} disabled={update.isPending} onClick={() => update.mutate("close")}>Закрыть</button>}
        </div>}
      </header>
      <div className="max-h-[62vh] min-h-48 space-y-3 overflow-y-auto bg-slate-50 p-4">
        {chat.isPending && <p className="text-sm text-slate-500">Загружаем переписку…</p>}
        {canLoadOlder && <button disabled={previous.isPending} onClick={() => previous.mutate(messages[0].id)} className={action}>Ранние сообщения</button>}
        {messages.map((message) => (
          <article key={message.id} className={"w-fit max-w-[90%] break-words text-sm " + (
            message.sender === "system" ? "mx-auto text-center text-xs text-slate-500" :
            "rounded-2xl px-4 py-3 " + (message.sender === "customer" ? "border border-slate-200 bg-white" : "ml-auto bg-emerald-100 text-emerald-950")
          )}>
            {message.sender !== "system" && <p className="mb-1 text-xs font-medium opacity-75">{senders[message.sender]} · {date.format(new Date(message.created_at))}</p>}
            <p className="whitespace-pre-wrap">{message.text}</p>
            <Sources sources={message.sources} />
          </article>
        ))}
      </div>
      {(chat.error || update.error || send.error || previous.error) && <p className="p-3 text-sm text-rose-700" role="alert">{(chat.error || update.error || send.error || previous.error)?.message}</p>}
      {conv?.status === "operator" && manage && (
        <form className="flex flex-wrap gap-2 border-t border-slate-100 p-4" onSubmit={(event) => { event.preventDefault(); if (text.trim()) send.mutate(); }}>
          <textarea aria-label="Ответ клиенту" placeholder="Сообщение в Telegram" value={text} onChange={(event) => setText(event.target.value)} rows={2} maxLength={16000} className={control + " min-w-40 flex-1 resize-y"} />
          <button disabled={!text.trim() || send.isPending} className="self-end rounded-lg bg-emerald-700 px-4 py-2 text-sm font-medium text-white disabled:opacity-50">
            {send.isPending ? "Отправляем…" : "Отправить"}
          </button>
        </form>
      )}
    </section>
  );
}
