"use client";

import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowDown, ArrowLeft, ArrowRight, Bot, CheckCircle2, ChevronRight, Clock3, Headphones, MessagesSquare, Search, Send, UserRound } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe, useUsers } from "../api/auth";
import { useBots } from "../api/bots";
import { api, ApiError, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";
import PageHeading from "../components/PageHeading";
import { composerMode, mergeMessages, nearLatest } from "../chat-ui";

const statuses = {
  bot: ["Отвечает бот", "green"],
  waiting_operator: ["Ждёт специалиста", "amber"],
  operator: ["У специалиста", "violet"],
  closed: ["Закрыт", "neutral"],
};
const senders = { customer: "Клиент", bot: "Бот", operator: "Специалист", system: "Система" };

interface Conversation {
  id: string;
  demo?: boolean;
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
const control = "control";
const action = "button button-secondary";

type ConversationList = { items: Conversation[]; has_more: boolean };
const summary = [
  { status: "waiting_operator", label: "В очереди", icon: Clock3, tone: "amber" },
  { status: "bot", label: "Отвечает бот", icon: Bot, tone: "violet" },
  { status: "operator", label: "У специалиста", icon: Headphones, tone: "green" },
  { status: "closed", label: "Закрыты", icon: CheckCircle2, tone: "neutral" },
] as const;

function initials(item: Conversation) {
  return item.first_name ? [item.first_name, item.last_name].filter(Boolean).map((part) => part?.[0]).join("").toUpperCase() : "";
}

function Avatar({ item }: { item: Conversation }) {
  return <span className="conversation-avatar" aria-hidden>{initials(item) || <UserRound size={17} />}</span>;
}

export default function ConversationsPage() {
  const [status, setStatus] = useState("");
  const [bot, setBot] = useState("");
  const [search, setSearch] = useState("");
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(1);
  const [selection, select] = useState<Conversation | null>(null);
  const [detailOnMobile, setDetailOnMobile] = useState(false);
  const bots = useBots();
  useEffect(() => {
    const timer = setTimeout(() => {
      setQuery(search.trim());
      setPage(1);
    }, 280);
    return () => clearTimeout(timer);
  }, [search]);
  const params = new URLSearchParams({ status, q: query, page: String(page) });
  if (bot) params.set("bot_id", bot);
  const list = useQuery({
    queryKey: ["conversations", params.toString()],
    queryFn: ({ signal }) => api<ConversationList>("/conversations?" + params, { signal }),
    refetchInterval: 3500,
  });
  const counts = useQuery({
    queryKey: ["conversations", "summary", bot],
    queryFn: ({ signal }) => api<Partial<Record<Conversation["status"], number>>>(
      "/conversations/summary" + (bot ? "?" + new URLSearchParams({ bot_id: bot }) : ""), { signal },
    ),
    refetchInterval: 12000,
  });
  const selected = selection
    ? list.data?.items.find((item) => item.id === selection.id) ?? selection
    : list.data?.items[0];

  function filterBy(value: string) {
    setStatus(value);
    setPage(1);
    setDetailOnMobile(false);
  }

  return (
    <div className="page-wrap conversations-page" data-mobile-detail={detailOnMobile && !!selected}>
      <PageHeading section="Поддержка" title="Диалоги" description="Следите за ответами бота и подключайтесь, когда клиенту нужен специалист." icon={Headphones} />
      <div className="summary-grid" aria-label="Сводка по диалогам">
        {summary.map(({ status: value, label, icon: Icon, tone }) => (
          <button key={value} type="button" className="summary-card" aria-pressed={status === value}
            onClick={() => filterBy(status === value ? "" : value)}>
            <span className={`summary-icon tone-${tone}`}><Icon size={18} aria-hidden /></span>
            <span className="summary-content"><strong>{counts.data ? counts.data[value] ?? 0 : "—"}</strong><span>{label}</span></span>
            <ArrowRight className="summary-arrow" size={16} aria-hidden />
          </button>
        ))}
      </div>
      <div className="inbox" data-mobile-detail={detailOnMobile && !!selected}>
        <section aria-label="Список диалогов" className="panel inbox-list">
          <div className="inbox-tools">
            <h2>Входящие</h2>
            <label className="search-control">
              <Search size={17} aria-hidden />
              <input aria-label="Поиск диалога" placeholder="Имя, ник или сообщение" value={search}
                onChange={(event) => setSearch(event.target.value)} maxLength={200} />
            </label>
            <div className="inbox-filters">
              <select aria-label="Статус" className={control} value={status} onChange={(event) => filterBy(event.target.value)}>
                <option value="">Все статусы</option>
                {Object.entries(statuses).map(([value, [label]]) => <option key={value} value={value}>{label}</option>)}
              </select>
              <select aria-label="Бот" className={control} value={bot} onChange={(event) => { setBot(event.target.value); setPage(1); }}>
                <option value="">Все боты</option>
                {bots.data?.map((item) => <option key={item.id} value={item.id}>@{item.username}</option>)}
              </select>
            </div>
          </div>
          {list.error && <p className="panel-feedback error" role="alert">{list.error.message}</p>}
          {list.isPending && <p className="panel-feedback">Загружаем диалоги…</p>}
          {list.data?.items.length === 0 && <p className="panel-feedback">Диалогов по этим фильтрам пока нет.</p>}
          <ul className="inbox-rows">
            {list.data?.items.map((item) => (
              <li key={item.id} data-status={item.status}>
                <button type="button" aria-pressed={selected?.id === item.id} onClick={() => { select(item); setDetailOnMobile(true); }}>
                  <Avatar item={item} />
                  <span className="inbox-row-text"><strong>{title(item)}</strong><Status value={item.status} /></span>
                  <span className="inbox-row-date">{date.format(new Date(item.last_message_at))}</span>
                  <ChevronRight className="inbox-chevron" size={15} aria-hidden />
                </button>
              </li>
            ))}
          </ul>
          {(page > 1 || list.data?.has_more) && <div className="inbox-pagination">
            <button disabled={page === 1} onClick={() => setPage(page - 1)} className={action}>Назад</button>
            <span>Страница {page}</span>
            <button disabled={!list.data?.has_more} onClick={() => setPage(page + 1)} className={action}>Далее</button>
          </div>}
        </section>

        {selected ? <Chat key={selected.id} selected={selected} mobileOpen={detailOnMobile} onBack={() => setDetailOnMobile(false)} /> : (
          <section className="panel inbox-detail inbox-empty">
            <span className="summary-icon tone-violet"><MessagesSquare size={22} aria-hidden /></span>
            <h2>Переписка</h2>
            <p>Выберите диалог из списка.</p>
          </section>
        )}
      </div>
    </div>
  );
}

function Status({ value }: { value: keyof typeof statuses }) {
  return <span className={`status-pill tone-${statuses[value][1]}`}>{statuses[value][0]}</span>;
}

function Chat({ selected, mobileOpen, onBack }: { selected: Conversation; mobileOpen: boolean; onBack: () => void }) {
  const me = useMe();
  const cache = useQueryClient();
  const [text, setText] = useState("");
  const [older, setOlder] = useState<Message[]>([]);
  const viewport = useRef<HTMLDivElement>(null);
  const composer = useRef<HTMLTextAreaElement>(null);
  const followLatest = useRef(true);
  const prepend = useRef<{ height: number; offset: number } | null>(null);
  const [showLatest, setShowLatest] = useState(false);
  const path = "/conversations/" + selected.id;
  const chat = useQuery({
    queryKey: ["conversation", selected.id],
    queryFn: ({ signal }) => api<{ conversation: Conversation; messages: Message[] }>(path, { signal }),
    refetchInterval: ({ state }) => state.data?.conversation.status === "closed" ? false : 2500,
  });
  const conv = chat.data?.conversation;
  const assignee = conv?.status === "operator" ? conv.assigned_user_id : null;
  const team = useUsers(!!assignee && assignee !== me.data?.id);
  const assigneeName = assignee === me.data?.id ? "Вы ведёте диалог" : team.data?.find((person) => person.id === assignee)?.name;
  const manage = me.data?.role === "owner" || !conv?.assigned_user_id || conv.assigned_user_id === me.data?.id;
  const mode = conv && composerMode(conv.status, manage);
  const refresh = () => Promise.all([
    cache.invalidateQueries({ queryKey: ["conversations"] }),
    cache.invalidateQueries({ queryKey: ["conversation", selected.id] }),
  ]);
  const update = useMutation({
    mutationFn: (command: "take" | "release" | "close") => post<void>(path + "/" + command),
    onSettled: refresh,
  });
  const send = useMutation({
    mutationFn: (text: string) => post(path + "/messages", { text }),
    onSuccess: () => setText(""),
    onSettled: refresh,
  });
  const previous = useMutation({
    mutationFn: (before: number) => api<{ messages: Message[] }>(path + "?before=" + before),
    onSuccess: (data) => {
      const node = viewport.current;
      if (!data.messages.length || !node) return;
      prepend.current = { height: node.scrollHeight, offset: node.scrollTop };
      setOlder((current) => [...data.messages, ...current]);
    },
  });
  const messages = useMemo(() => mergeMessages(older, chat.data?.messages ?? []), [older, chat.data?.messages]);
  const canLoadOlder = previous.data ? previous.data.messages.length === 100 : chat.data?.messages.length === 100;
  const latest = messages.at(-1)?.id;

  useLayoutEffect(() => {
    const node = viewport.current;
    if (!node) return;
    if (prepend.current) {
      const { height, offset } = prepend.current;
      prepend.current = null;
      node.scrollTop = offset + node.scrollHeight - height;
    } else if (followLatest.current) {
      node.scrollTop = node.scrollHeight;
    }
  }, [latest, older, mobileOpen]);

  useEffect(() => {
    if (mode === "write" && update.isSuccess && update.variables === "take") composer.current?.focus({ preventScroll: true });
  }, [mode, update.isSuccess, update.variables]);

  function goToLatest() {
    followLatest.current = true;
    if (viewport.current) viewport.current.scrollTop = viewport.current.scrollHeight;
    setShowLatest(false);
  }

  return (
    <section aria-label="Переписка" className="panel inbox-detail">
      <header className="chat-header">
        <button type="button" className="icon-button chat-back" onClick={onBack} aria-label="К диалогам"><ArrowLeft size={20} /></button>
        <Avatar item={selected} />
        <div className="chat-contact">
          <h2>{title(selected)}</h2>
          <div className="chat-tags">
            <Status value={conv?.status ?? selected.status} />
            {assignee && assigneeName && <span className="assignee-name">{assigneeName}</span>}
            <span className="status-pill tone-neutral">{selected.demo ? "Демо-диалог" : "Telegram"}</span>
          </div>
        </div>
        {conv && conv.status !== "closed" && <div className="chat-actions">
          {conv.status !== "operator" && <button className="button button-primary" disabled={update.isPending} onClick={() => update.mutate("take")}>Взять диалог</button>}
          {manage && conv.status !== "bot" && <button className={action} disabled={update.isPending} onClick={() => update.mutate("release")}>Вернуть боту</button>}
          {manage && <button className={action} disabled={update.isPending} onClick={() => update.mutate("close")}>Закрыть</button>}
        </div>}
      </header>
      <div className="chat-body">
        <div className="chat-messages" ref={viewport} role="region" aria-label="История сообщений" tabIndex={0}
          onScroll={(event) => {
            const atBottom = nearLatest(event.currentTarget);
            followLatest.current = atBottom;
            setShowLatest(!atBottom);
          }}>
          {chat.isPending && <p className="panel-feedback">Загружаем переписку…</p>}
          {chat.data && !messages.length && <p className="panel-feedback">В диалоге пока нет сообщений.</p>}
          {canLoadOlder && messages[0] && <button disabled={previous.isPending} onClick={() => previous.mutate(messages[0].id)} className={action}>Ранние сообщения</button>}
          {messages.map((message) => (
            <article key={message.id} className={`message message-${message.sender}`}>
              {message.sender !== "system" && <p className="message-label">{senders[message.sender]} <span>{date.format(new Date(message.created_at))}</span></p>}
              <p className="message-text">{message.text}</p>
              <Sources sources={message.sources} />
            </article>
          ))}
        </div>
        {showLatest && <button className="button button-secondary chat-latest" type="button" onClick={goToLatest}>
          К последнему <ArrowDown size={14} aria-hidden />
        </button>}
      </div>
      {(chat.error || update.error || send.error || previous.error) && <p className="panel-feedback error" role="alert">{update.error instanceof ApiError && update.error.status === 409 && update.variables === "take" ? "Диалог уже взял другой оператор." : (chat.error || update.error || send.error || previous.error)?.message}</p>}
      {mode === "take" && <p className="composer-hint">Нажмите «Взять диалог», чтобы написать клиенту из панели.</p>}
      {mode === "assigned" && <p className="composer-hint">Сообщения отправляет специалист, который ведёт диалог.</p>}
      {mode === "closed" && <p className="composer-hint">Диалог закрыт. История доступна для просмотра.</p>}
      {mode === "write" && (
        <form className="chat-compose" onSubmit={(event) => {
          event.preventDefault();
          const value = text.trim();
          if (!value || send.isPending || update.isPending) return;
          goToLatest();
          send.mutate(value);
        }}>
          <textarea ref={composer} aria-label="Ответ клиенту" placeholder={selected.demo ? "Сообщение в демо-диалог" : "Сообщение в Telegram"} value={text} readOnly={send.isPending} onChange={(event) => setText(event.target.value)} rows={2} maxLength={16000} className={control} />
          <button disabled={!text.trim() || send.isPending || update.isPending} className="button button-primary">
            <Send size={15} aria-hidden />{send.isPending ? "Отправляем…" : "Отправить"}
          </button>
        </form>
      )}
    </section>
  );
}
