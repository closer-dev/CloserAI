"use client";

import { Bot as BotIcon, Plus, ArrowUpRight, KeyRound, Power, SlidersHorizontal } from "lucide-react";
import DataTools from "./DataTools";
import ConfirmAction from "../components/ConfirmAction";
import ActionDialog from "../components/ActionDialog";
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
  const [chosen, setChosen] = useState("");
  const active = bots.data?.find((bot) => bot.id === chosen) ?? bots.data?.[0];

  return (
    <div className="page-wrap">
      <PageHeading title="Telegram-боты" description="Подключение и настройка ботов поддержки.">
        {active && isOwner && <ActionDialog title="Подключить бота">{(close) =>
          <ConnectForm onConnected={(bot) => { setChosen(bot.id); close(); }} />
        }</ActionDialog>}
      </PageHeading>

      {bots.isPending && <p className="mt-6 text-sm text-gray-500">Загрузка…</p>}
      {bots.error && <p className="mt-6 text-sm text-red-600">{bots.error.message}</p>}

      {active && (
        <>
          {bots.data && bots.data.length > 1 && (
            <div className="bot-picker" role="group" aria-label="Выбор бота">
              {bots.data.map((bot) => (
                <button key={bot.id} type="button" aria-pressed={active.id === bot.id} onClick={() => setChosen(bot.id)}>
                  <BotIcon size={17} aria-hidden />
                  <span>@{bot.username}</span>
                </button>
              ))}
            </div>
          )}
          {bots.data?.map((bot) => (
            <div key={bot.id} hidden={bot.id !== active.id}><BotCard bot={bot} editable={isOwner} /></div>
          ))}
        </>
      )}

      {bots.data && bots.data.length === 0 && !isOwner && (
        <p className="panel content-card text-sm text-gray-600">
          Бот ещё не подключён. Подключить его может владелец компании.
        </p>
      )}

      {bots.data && !active && isOwner && <ConnectForm onConnected={(bot) => setChosen(bot.id)} />}
    </div>
  );
}

// ---------- подключение ----------

function ConnectForm({ onConnected }: { onConnected: (bot: Bot) => void }) {
  const connect = useConnectBot();
  const { register, handleSubmit, formState, reset } = useForm({
    resolver: zodResolver(z.object({ token })),
  });

  const onSubmit = handleSubmit((data) =>
    connect.mutate(data, {
      onSuccess: (bot) => {
        reset();
        onConnected(bot);
      },
    }),
  );

  return (
    <form onSubmit={onSubmit} className="panel content-card bot-connect" noValidate>
      <h2><Plus size={20} aria-hidden />Подключить бота</h2>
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
          <div><h2><a href={bot.link} target="_blank" rel="noreferrer" className="bot-link">@{bot.username}<ArrowUpRight size={14} aria-hidden /></a></h2>
          <p>Подключён {new Date(bot.created_at).toLocaleDateString("ru-RU")}</p></div>
        </div>
        <div className="flex items-center gap-3">
          <StatusBadge active={bot.is_active} />
          {editable && <ToggleActive bot={bot} />}
        </div>
      </header>
      <SettingsForm bot={bot} editable={editable} />
      {editable && <DataTools bot={bot.id} />}
      {editable && (
        <footer className="bot-footer">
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
      className={`status-pill tone-${active ? "green" : "neutral"}`}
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
        className="button button-secondary"
      >
        <Power size={15} aria-hidden />{bot.is_active ? "Выключить" : "Включить"}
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
    <form onSubmit={onSubmit} className="bot-form" noValidate>
      <fieldset disabled={!editable} className="bot-fields">
        <div className="bot-greeting">
          <TextArea
            label="Приветствие"
            hint="Сообщение при запуске бота. Оставьте поле пустым для стандартного приветствия."
            rows={2}
            {...register("greeting")}
            error={e.greeting?.message}
          />
          {watch("greeting")?.trim() && <div className="greeting-preview">
            <span>@{bot.username}</span>
            <p>{watch("greeting")}</p>
          </div>}
        </div>
        <TextArea
          label="Инструкция для бота"
          hint="Опишите тон общения, темы и ограничения."
          rows={5}
          {...register("system_prompt")}
          error={e.system_prompt?.message}
        />
        <div className="threshold-control">
          <label htmlFor={bot.id + "-threshold"}><SlidersHorizontal size={17} aria-hidden />Порог передачи оператору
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
        <KeyRound size={16} aria-hidden />Сменить токен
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
  return (
    <div className="text-right">
      <ConfirmAction danger title={`Отключить @${bot.username}?`} action="Отключить"
        message="Все диалоги этого бота будут удалены." disabled={remove.isPending}
        onConfirm={() => remove.mutate()}>
        Отключить бота
      </ConfirmAction>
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
