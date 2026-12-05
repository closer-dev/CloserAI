"use client";

import { Bot as BotIcon, Plus, SquareArrowOutUpRight } from "lucide-react";
import PageHeading from "../components/PageHeading";
import { useId, useState, type Ref, type TextareaHTMLAttributes } from "react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useMe } from "../api/auth";
import { type Bot, useBots, useConnectBot, useDeleteBot, useUpdateBot } from "../api/bots";
import Field from "../components/Field";
import SubmitButton from "../components/SubmitButton";

// Те же ограничения, что в bot/domain: длины в символах, порог 0..1.
const token = z
  .string()
  .trim()
  .regex(/^[0-9]{5,20}:[A-Za-z0-9_-]{30,}$/, "Скопируйте токен из @BotFather целиком");

const settings = z.object({
  system_prompt: z.string().max(4000, "Не больше 4000 символов"),
  greeting: z.string().max(1000, "Не больше 1000 символов"),
  handoff_threshold: z
    .number("Введите число от 0 до 1")
    .min(0, "Не меньше 0")
    .max(1, "Не больше 1"),
});

export default function SettingsPage() {
  const me = useMe();
  const bots = useBots();
  const isOwner = me.data?.role === "owner";

  return (
    <div className="page-wrap">
      <PageHeading section="Каналы" title="Telegram-боты" description="Подключайте ботов и настраивайте, как они отвечают и передают диалоги." icon={BotIcon} />

      {bots.isPending && <p className="mt-6 text-sm text-gray-500">Загрузка…</p>}
      {bots.error && <p className="mt-6 text-sm text-red-600">{bots.error.message}</p>}

      {bots.data?.map((b) => <BotCard key={b.id} bot={b} editable={isOwner} />)}

      {bots.data && bots.data.length === 0 && !isOwner && (
        <p className="mt-6 rounded-lg border bg-white p-4 text-sm text-gray-600">
          Бот ещё не подключён. Подключить его может владелец компании.
        </p>
      )}

      {bots.data && isOwner && <ConnectForm first={bots.data.length === 0} />}
    </div>
  );
}

// ---------- подключение ----------

function ConnectForm({ first }: { first: boolean }) {
  const connect = useConnectBot();
  const [open, setOpen] = useState(first);
  const { register, handleSubmit, formState, reset } = useForm({
    resolver: zodResolver(z.object({ token })),
  });

  if (!open) {
    return (
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="button button-secondary mt-5"
      >
        <Plus size={17} aria-hidden />Подключить ещё одного бота
      </button>
    );
  }

  const onSubmit = handleSubmit((data) =>
    connect.mutate(data, {
      onSuccess: () => {
        reset();
        setOpen(false);
      },
    }),
  );

  return (
    <form onSubmit={onSubmit} className="panel content-card mt-5" noValidate>
      <h2 className="font-medium">Подключить бота</h2>
      <ol className="mt-2 mb-4 list-decimal space-y-1 pl-5 text-sm text-gray-600">
        <li>
          Откройте{" "}
          <a href="https://t.me/BotFather" target="_blank" rel="noreferrer" className="underline">
            @BotFather
          </a>{" "}
          в Telegram и создайте бота командой <code>/newbot</code>.
        </li>
        <li>Скопируйте токен, который пришлёт BotFather, и вставьте его сюда.</li>
      </ol>
      <Field
        label="Токен бота" type="password"
        placeholder="123456789:AA…"
        autoComplete="off"
        spellCheck={false}
        {...register("token")}
        error={formState.errors.token?.message}
      />
      {connect.error && <p className="mt-3 text-sm text-red-600">{connect.error.message}</p>}
      <div className="mt-4 flex items-center gap-3">
        <SubmitButton pending={connect.isPending}>Подключить</SubmitButton>
        {!first && (
          <button type="button" onClick={() => setOpen(false)} className="text-sm text-gray-500 hover:text-gray-900">
            Отмена
          </button>
        )}
      </div>
    </form>
  );
}

// ---------- карточка бота ----------

function BotCard({ bot, editable }: { bot: Bot; editable: boolean }) {
  return (
    <section className="panel bot-card">
      <header className="bot-card-top">
        <div className="card-heading"><span className="summary-icon tone-violet"><BotIcon size={20} aria-hidden /></span>
          <div><h2><a href={bot.link} target="_blank" rel="noreferrer" className="bot-link">@{bot.username}<SquareArrowOutUpRight size={14} aria-hidden /></a></h2>
          <p>Подключён {new Date(bot.created_at).toLocaleDateString("ru-RU")}</p></div>
        </div>
        <div className="flex items-center gap-3">
          <StatusBadge active={bot.is_active} />
          {editable && <ToggleActive bot={bot} />}
        </div>
      </header>
      <SettingsForm bot={bot} editable={editable} />
      {editable && (
        <footer className="flex flex-wrap items-start justify-between gap-4 border-t p-4">
          <ReplaceToken bot={bot} />
          <DeleteBot bot={bot} />
        </footer>
      )}
    </section>
  );
}

function StatusBadge({ active }: { active: boolean }) {
  return (
    <span
      className={`rounded-full px-2 py-0.5 text-xs font-medium ${
        active ? "bg-green-100 text-green-800" : "bg-gray-100 text-gray-600"
      }`}
    >
      {active ? "Отвечает клиентам" : "Выключен"}
    </span>
  );
}

function ToggleActive({ bot }: { bot: Bot }) {
  const update = useUpdateBot(bot.id);
  return (
    <>
      <button
        type="button"
        disabled={update.isPending}
        onClick={() => update.mutate({ is_active: !bot.is_active })}
        className="rounded border px-3 py-1 text-sm hover:bg-gray-50 disabled:opacity-50"
      >
        {bot.is_active ? "Выключить" : "Включить"}
      </button>
      {update.error && <span className="text-xs text-red-600">{update.error.message}</span>}
    </>
  );
}

function SettingsForm({ bot, editable }: { bot: Bot; editable: boolean }) {
  const update = useUpdateBot(bot.id);
  const { register, handleSubmit, formState, reset, watch } = useForm({
    resolver: zodResolver(settings),
    values: {
      system_prompt: bot.system_prompt,
      greeting: bot.greeting,
      handoff_threshold: bot.handoff_threshold,
    },
  });
  const e = formState.errors;

  const onSubmit = handleSubmit((data) => update.mutate(data, { onSuccess: (b) => reset(b) }));

  return (
    <form onSubmit={onSubmit} className="space-y-4 p-4" noValidate>
      <fieldset disabled={!editable} className="space-y-4">
        <TextArea
          label="Приветствие"
          hint="Отправляется клиенту, когда он открывает бота (/start). Пусто — стандартное приветствие."
          rows={2}
          {...register("greeting")}
          error={e.greeting?.message}
        />
        <TextArea
          label="Инструкция для бота"
          hint="Как боту общаться с клиентами: тон, о чём говорить, чего избегать."
          rows={5}
          {...register("system_prompt")}
          error={e.system_prompt?.message}
        />
        <div className="threshold-control">
          <label htmlFor={bot.id + "-threshold"}>Порог передачи оператору
            <output htmlFor={bot.id + "-threshold"}>{watch("handoff_threshold").toLocaleString("ru-RU")}</output>
          </label>
          <input id={bot.id + "-threshold"} type="range" min="0" max="1" step="0.01"
            aria-describedby={bot.id + "-threshold-hint"}
            {...register("handoff_threshold", { valueAsNumber: true })} />
          <p id={bot.id + "-threshold-hint"}>Чем выше порог, тем чаще бот приглашает оператора, когда в базе знаний мало подходящей информации.</p>
        </div>
      </fieldset>
      {editable && (
        <div className="flex items-center gap-3">
          <SubmitButton pending={update.isPending}>Сохранить</SubmitButton>
          {update.error && <span className="text-sm text-red-600">{update.error.message}</span>}
          {update.isSuccess && !formState.isDirty && <span className="text-sm text-green-700">Сохранено</span>}
        </div>
      )}
    </form>
  );
}

function ReplaceToken({ bot }: { bot: Bot }) {
  const update = useUpdateBot(bot.id);
  const [open, setOpen] = useState(false);
  const { register, handleSubmit, formState, reset } = useForm({
    resolver: zodResolver(z.object({ token })),
  });

  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className="text-sm text-gray-600 hover:text-gray-900">
        <span aria-hidden="true">•••• ••••　</span>Сменить токен
      </button>
    );
  }

  const onSubmit = handleSubmit((data) =>
    update.mutate(data, {
      onSuccess: () => {
        reset();
        setOpen(false);
      },
    }),
  );

  return (
    <form onSubmit={onSubmit} className="w-full max-w-md space-y-2" noValidate>
      <p className="text-xs text-gray-500">
        Если токен отозван командой <code>/revoke</code> в @BotFather, вставьте новый токен этого же бота.
      </p>
      <Field
        label="Новый токен" type="password"
        autoComplete="off"
        spellCheck={false}
        {...register("token")}
        error={formState.errors.token?.message}
      />
      {update.error && <p className="text-sm text-red-600">{update.error.message}</p>}
      <div className="flex items-center gap-3">
        <SubmitButton pending={update.isPending}>Сменить</SubmitButton>
        <button type="button" onClick={() => setOpen(false)} className="text-sm text-gray-500 hover:text-gray-900">
          Отмена
        </button>
      </div>
    </form>
  );
}

function DeleteBot({ bot }: { bot: Bot }) {
  const remove = useDeleteBot(bot.id);
  const onClick = () => {
    if (window.confirm(`Отключить @${bot.username}? Все диалоги этого бота будут удалены.`)) {
      remove.mutate();
    }
  };
  return (
    <div className="text-right">
      <button
        type="button"
        onClick={onClick}
        disabled={remove.isPending}
        className="text-sm text-red-600 hover:text-red-800 disabled:opacity-50"
      >
        Отключить бота
      </button>
      {remove.error && <p className="text-xs text-red-600">{remove.error.message}</p>}
    </div>
  );
}

// ---------- поле ввода ----------

interface TextAreaProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
  label: string;
  hint?: string;
  error?: string;
  ref?: Ref<HTMLTextAreaElement>;
}

function TextArea({ label, hint, error, ...input }: TextAreaProps) {
  const id = useId();
  return (
    <div className="form-field">
      <label htmlFor={id}>{label}</label>
      {hint && <span id={id + "-hint"} className="text-xs text-gray-500">{hint}</span>}
      <textarea {...input} id={id} className="control resize-y" aria-invalid={!!error}
        aria-describedby={[hint && id + "-hint", error && id + "-error"].filter(Boolean).join(" ") || undefined} />
      {error && <span id={id + "-error"} className="error text-xs">{error}</span>}
    </div>
  );
}
