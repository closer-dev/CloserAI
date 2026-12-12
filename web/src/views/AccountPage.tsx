"use client";

import { UserRound } from "lucide-react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import PageHeading from "../components/PageHeading";
import Field from "../components/Field";
import SubmitButton from "../components/SubmitButton";
import { useChangePassword, useLogoutAll, useMe } from "../api/auth";

const passwordSchema = z.object({
  current_password: z.string().min(1, "Введите текущий пароль"),
  new_password: z.string()
    .refine(value => [...value].length >= 8, "Минимум 8 символов")
    .refine(value => new TextEncoder().encode(value).length <= 72, "Максимум 72 байта: кириллица и эмодзи занимают больше одного байта"),
  confirm_password: z.string().min(1, "Повторите новый пароль"),
}).refine(value => value.new_password === value.confirm_password, {
  message: "Пароли не совпадают", path: ["confirm_password"],
});

export default function AccountPage() {
  const me = useMe();
  const logoutAll = useLogoutAll();
  return (
    <div className="page-wrap">
      <PageHeading section="Доступ" title="Аккаунт" description="Ваш профиль, пароль и управление сессиями." icon={UserRound} />
      <section className="panel content-card">
        <h2>{me.data?.name}</h2>
        <p>{me.data?.email}</p>
        <ChangePasswordForm disabled={logoutAll.isPending} />
        <h3 className="mt-5">Сессии</h3>
        <p className="mt-2 text-sm text-gray-500">Завершите все сессии, включая текущую. На каждом устройстве потребуется снова войти.</p>
        <button type="button" className="button button-secondary mt-4" disabled={logoutAll.isPending} onClick={() => logoutAll.mutate()}>
          {logoutAll.isPending ? "Завершаем сессии…" : "Выйти на всех устройствах"}
        </button>
        {logoutAll.error && <p className="mt-3 text-sm text-red-600" role="alert">{logoutAll.error.message}</p>}
      </section>
    </div>
  );
}

function ChangePasswordForm({ disabled }: { disabled: boolean }) {
  const change = useChangePassword();
  const { register, handleSubmit, reset, formState: { errors } } = useForm({ resolver: zodResolver(passwordSchema) });
  const submit = handleSubmit(({ current_password, new_password }) => {
    if (change.isPending || disabled) return;
    change.mutate({ current_password, new_password }, { onSuccess: () => reset() });
  });
  return (
    <div className="mt-5">
      <h3>Смена пароля</h3>
      <p className="mt-2 text-sm text-gray-500">После смены пароля все сессии завершатся. Войдите снова с новым паролем.</p>
      <form className="mt-4 flex max-w-md flex-col gap-4" onSubmit={submit} noValidate>
        <fieldset className="flex min-w-0 flex-col gap-4" disabled={disabled || change.isPending}>
          <Field label="Текущий пароль" type="password" autoComplete="current-password" {...register("current_password")} error={errors.current_password?.message} />
          <Field label="Новый пароль" type="password" autoComplete="new-password" {...register("new_password")} error={errors.new_password?.message} />
          <Field label="Повторите новый пароль" type="password" autoComplete="new-password" {...register("confirm_password")} error={errors.confirm_password?.message} />
          <p className="text-xs text-gray-500">Не менее 8 символов и не более 72 байт.</p>
          {change.error && <p className="error text-sm" role="alert">{change.error.message}</p>}
          <SubmitButton pending={change.isPending}>Сменить пароль</SubmitButton>
        </fieldset>
      </form>
    </div>
  );
}
