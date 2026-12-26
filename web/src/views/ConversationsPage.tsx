"use client";
import CasePanel, {type Suggestion} from "./CasePanel";
import ReviewAnswer from "../components/ReviewAnswer";

import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowDown, ArrowLeft, Bot, CheckCheck, Headphones, Search, Send, UserRound } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMe, useUsers } from "../api/auth";
import { useBots } from "../api/bots";
import { api, ApiError, post } from "../api/client";
import Sources, { type Source } from "../components/Sources";
import Artwork from "../components/Artwork";
import { composerMode, mergeMessages, nearLatest } from "../chat-ui";

const statuses = {
  bot: ["Отвечает бот", "violet"],
  waiting_operator: ["Ждёт специалиста", "amber"],
  operator: ["У специалиста", "blue"],
  closed: ["Закрыт", "green"],
};
const senders = { customer: "Клиент", bot: "Бот", operator: "Специалист", system: "Система" };

interface Conversation {
  id: string;
  demo?: boolean;
  site?: boolean;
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
const clock = new Intl.DateTimeFormat("ru", { hour: "2-digit", minute: "2-digit" });
const day = new Intl.DateTimeFormat("ru", { day: "numeric", month: "short" });

function Time({ value }: { value: string }) {
  const timestamp = new Date(value);
  const now = new Date();
  const today = timestamp.toDateString() === now.toDateString();
  const sameYear = timestamp.getFullYear() === now.getFullYear();
  const label = today ? clock.format(timestamp) : sameYear ? day.format(timestamp) : timestamp.toLocaleDateString("ru");
  return <time dateTime={value} title={date.format(timestamp)}>{label}</time>;
}

const title = (item: Conversation) => [item.first_name, item.last_name].filter(Boolean).join(" ") || (item.username ? "@" + item.username : "Клиент Telegram");
const control = "control";
const action = "button button-secondary";

type ConversationList = { items: Conversation[]; has_more: boolean };
const summary = [
  { status: "waiting_operator", label: "В очереди", icon: "queue", tone: "amber" },
  { status: "bot", label: "Отвечает бот", icon: "bot", tone: "violet" },
  { status: "operator", label: "У специалиста", icon: "headset", tone: "blue" },
  { status: "closed", label: "Закрыты", icon: "done", tone: "green" },
] as const;

function initials(item: Conversation) {
  return item.first_name ? [item.first_name, item.last_name].filter(Boolean).map((part) => part?.[0]).join("").toUpperCase() : "";
}

function Avatar({ item }: { item: Conversation }) {
  return <span className="conversation-avatar" data-hue={title(item).charCodeAt(0) % 5} aria-hidden>{initials(item) || <UserRound size={17} />}</span>;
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
  const [openError, setOpenError] = useState("");
  useEffect(() => {
    const id = new URLSearchParams(location.search).get("chat");
    if (!id || !/^[0-9a-f-]{36}$/.test(id)) return;
    const controller = new AbortController();
    api<{conversation: Conversation}>("/conversations/" + id, {signal: controller.signal}).then(({conversation}) => {
      select(conversation);
      setDetailOnMobile(true);
    }).catch(() => { if (!controller.signal.aborted) setOpenError("Не удалось открыть выбранный диалог"); });
    return () => controller.abort();
  }, []);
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

  const filtered = Boolean(status || bot || search);
  return (
    <div className="page-wrap conversations-page" data-mobile-detail={detailOnMobile && !!selected}>
      <div className="inbox" data-mobile-detail={detailOnMobile && !!selected}>
        <section aria-label="Список диалогов" className="inbox-list">
          <div className="inbox-tools">
            <div className="inbox-title">
              <h1>Диалоги</h1>
              {filtered && <button type="button" onClick={() => {
                filterBy(""); setBot(""); setSearch(""); setQuery("");
              }}>Сбросить фильтры</button>}
            </div>
            <label className="search-control">
              <Search size={18} aria-hidden />
              <input type="search" aria-label="Поиск диалога" placeholder="Поиск по диалогам" value={search}
                onChange={(event) => setSearch(event.target.value)} maxLength={200} />
            </label>
            <div className="summary-grid" role="group" aria-label="Статус диалога">
              {summary.map(({ status: value, label, icon, tone }) => (
                <button key={value} type="button" className={`queue-filter tone-${tone}`} aria-pressed={status === value}
                  onClick={() => filterBy(status === value ? "" : value)}>
                  <Artwork name={icon} />
                  {label}
                  <strong>{counts.data ? counts.data[value] ?? 0 : "—"}</strong>
                </button>
              ))}
            </div>
            <div className="inbox-filters">
              <button type="button" aria-pressed={!status} onClick={() => filterBy("")}>Все статусы</button>
              <select aria-label="Бот" className={control} value={bot} onChange={(event) => { setBot(event.target.value); setPage(1); }}>
                <option value="">Все боты</option>
                {bots.data?.map((item) => <option key={item.id} value={item.id}>@{item.username}</option>)}
              </select>
            </div>
          </div>
          {list.error && <p className="panel-feedback error" role="alert">{list.error.message}</p>}
          {list.isPending && <p className="panel-feedback">Загружаем диалоги…</p>}
          {list.data?.items.length === 0 && <p className="panel-feedback">{filtered ? "По выбранным фильтрам ничего не найдено." : "Здесь появятся новые обращения."}</p>}
          <ul className="inbox-rows">
            {openError && <li role="alert">{openError}</li>}
            {list.data?.items.map((item) => (
              <li key={item.id} data-status={item.status}>
                <button type="button" aria-pressed={selected?.id === item.id} onClick={() => {
                  select(item);
                  setDetailOnMobile(true);
                  if (window.matchMedia("(max-width: 840px)").matches) window.scrollTo(0, 0);
                }}>
                  <Avatar item={item} />
                  <span className="inbox-row-text"><strong title={title(item)}>{title(item)}</strong><Status value={item.status} /></span>
                  <span className="inbox-row-date"><Time value={item.last_message_at} /></span>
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
          <section className="inbox-detail inbox-empty">
            <Artwork name="messages" />
            <h2>Переписка</h2>
            <p>{list.data?.items.length ? "Выберите диалог из списка." : "Здесь будет история сообщений клиента."}</p>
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
  const [panel, show] = useState(false);
  const [task, setTask] = useState("");
  const [assist, setAssist] = useState<Suggestion>();
  const card = "/support/"+selected.bot_id+"/cases/"+selected.id;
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
    mutationFn: (text: string) => post(path + "/messages", { text, expected_message: assist?.last }),
    onSuccess: (_, value) => {
      if (assist) {
        void post(card+"/assist/"+assist.id,{decision:assist.answer.text.trim()===value?"accepted":"edited"}).catch(()=>undefined);
        setAssist(undefined);
      }
      if (/напиш(у|ем)|сообщ(у|им)|позвон(ю|им)|уточн(ю|им)|свяж(усь|емся)|верн(усь|ёмся)|завтра/iu.test(value)) setTask(value);
      setText("");
    },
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
  const [dismissed,dismiss] = useState<number>();
  const lastPublic = messages.filter(m=>m.sender!=="system").at(-1);
  const suggest = mode==="write" && !!assignee && assignee===me.data?.id && !!latest && dismissed!==latest && !!lastPublic && lastPublic.sender!=="operator" && !assist;
  const auto = useQuery({
    queryKey:["auto-assist",card,latest,assignee],
    queryFn:()=>post<Suggestion>(card+"/assist",{action:"draft",expected:latest}),
    enabled:suggest, retry:false, staleTime:Infinity, refetchOnWindowFocus:false,
  });
  const ready = suggest && auto.data?.last===latest ? auto.data : undefined;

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
    <section aria-label="Переписка" className="inbox-detail">
      <header className="chat-header">
        <button type="button" className="icon-button chat-back" onClick={onBack} aria-label="К диалогам"><ArrowLeft size={20} /></button>
        <Avatar item={selected} />
        <div className="chat-contact">
          <h2>{title(selected)}</h2>
          <div className="chat-tags">
            <Status value={conv?.status ?? selected.status} />
            {assignee && assigneeName && <span className="assignee-name">{assigneeName}</span>}
            <span className="chat-channel">{selected.site ? "Сайт" : selected.demo ? "Демо-диалог" : "Telegram"}</span>
          </div>
        </div>
        {conv && <div className="chat-actions">
          <button type="button" className={action} aria-haspopup="dialog" disabled={send.isPending} onClick={()=>show(true)}>Карточка и ИИ</button>
          {conv.status !== "closed" && <>
          {conv.status !== "operator" && <button className="button button-primary" disabled={update.isPending} onClick={() => update.mutate("take")}><Headphones size={16} aria-hidden />Взять диалог</button>}
          {manage && conv.status !== "bot" && <button className={action} disabled={update.isPending} onClick={() => update.mutate("release")}><Bot size={16} aria-hidden />Вернуть боту</button>}
          {manage && <button className={action} disabled={update.isPending} onClick={() => update.mutate("close")}><CheckCheck size={16} aria-hidden />Закрыть</button>}
        </>}</div>}
      </header>
      {panel && <CasePanel auto={ready} pending={auto.isFetching} dismiss={()=>dismiss(latest)} path={card} name={title(selected)} writable={mode==="write" && assignee===me.data?.id} owner={me.data?.role==="owner"} initial={text} promiseText={task}
        close={()=>show(false)} clearTask={()=>setTask("")} insert={(s,v)=>{dismiss(latest);setAssist(s);setText(v);show(false);composer.current?.focus()}}/>}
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
          {messages.map((message, index) => {
            const current = new Date(message.created_at);
            const firstOfDay = !index || current.toDateString() !== new Date(messages[index - 1].created_at).toDateString();
            return (
              <Fragment key={message.id}>
                {firstOfDay && <time className="day-marker" dateTime={message.created_at}>
                  {current.toDateString() === new Date().toDateString() ? "Сегодня" : current.toLocaleDateString("ru", { day: "numeric", month: "long", year: "numeric" })}
                </time>}
                <article className={`message message-${message.sender}`}>
                  {message.sender !== "system" && <p className="message-label">
                    {message.sender === "bot" && <Bot size={14} aria-hidden />}
                    {message.sender === "operator" && <Headphones size={14} aria-hidden />}
                    {senders[message.sender]}
                    <time dateTime={message.created_at} title={date.format(current)}>{clock.format(current)}</time>
                  </p>}
                  <p className="message-text">{message.text}</p>
                  <Sources sources={message.sources} />
 {message.sender==="bot"&&conv&&<ReviewAnswer bot={conv.bot_id} conversation={conv.id} message={message.id}/>}
                </article>
              </Fragment>
            );
          })}
        </div>
        {showLatest && <button className="button button-secondary chat-latest" type="button" onClick={goToLatest}>
          К последнему <ArrowDown size={14} aria-hidden />
        </button>}
      </div>
      {(chat.error || update.error || send.error || previous.error) && <p className="panel-feedback error" role="alert">{update.error instanceof ApiError && update.error.status === 409 && update.variables === "take" ? "Диалог уже взял другой оператор." : (chat.error || update.error || send.error || previous.error)?.message}</p>}
      {suggest && !text && <div role="status" className="composer-hint">{ready ? <><span>{ready.signals?.tone} · </span><button className="desk-link" onClick={()=>show(true)}>Проверить черновик</button></> : auto.error ? "Черновик недоступен. Повторите в карточке клиента." : "Готовлю черновик…"}</div>}
      {task && <div className="composer-hint">Обещали клиенту ответить? <button className="desk-link" onClick={()=>show(true)}>Создать задачу</button> <button onClick={()=>setTask("")}>Пропустить</button></div>}
      {assist && mode==="write" && <div className="composer-hint">Черновик ИИ · проверьте перед отправкой. <button className="desk-link" onClick={()=>{void post(card+"/assist/"+assist.id,{decision:"declined"}).catch(()=>undefined);setAssist(undefined);setText("")}}>Убрать черновик</button></div>}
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
          <textarea ref={composer} aria-label="Ответ клиенту" placeholder={selected.site ? "Ответ посетителю" : selected.demo ? "Сообщение в демо-диалог" : "Сообщение в Telegram"} value={text} readOnly={send.isPending} onChange={(event) => setText(event.target.value)} rows={1} maxLength={16000} className={control} />
          <button aria-label="Отправить ответ" title="Отправить ответ" aria-busy={send.isPending} disabled={!text.trim() || send.isPending || update.isPending} className="button button-primary">
            <Send size={19} aria-hidden />
          </button>
        </form>
      )}
    </section>
  );
}
