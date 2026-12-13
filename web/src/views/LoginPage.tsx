"use client";

import { useState } from "react";
import { Eye, EyeOff } from "lucide-react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useRouter } from "next/navigation";
import { SessionRedirect, useReturnPath } from "../components/RequireAuth";
import { useLogin, useMe, useRegister } from "../api/auth";
import Field from "../components/Field";
import AuthFrame from "../components/AuthFrame";
import SubmitButton from "../components/SubmitButton";

const loginSchema = z.object({
  email: z.email("Введите корректный email"),
  password: z.string().min(1, "Введите пароль"),
});

const registerSchema = z.object({
  company_name: z.string().trim().min(1, "Укажите название компании").max(200),
  name: z.string().trim().min(1, "Укажите имя").max(200),
  email: z.email("Введите корректный email"),
  password: z.string().min(8, "Минимум 8 символов").max(72, "Максимум 72 символа"),
});

type Mode = "login" | "register";

export default function LoginPage() {
  const [mode, setMode] = useState<Mode>("login");
  const me = useMe();
  const from = useReturnPath();

  if (me.data) return <SessionRedirect href={from} />;

  return (
    <AuthFrame onModeChange={setMode} openOnArrival={from !== "/"}>
      <h2 id="auth-title">{mode === "login" ? "Вход в CloserAI" : "Регистрация"}</h2>
      <p className="auth-description">{mode === "login" ? "Войдите в рабочее пространство поддержки." : "Настройте пространство для своей команды."}</p>
      <div className="auth-switch" data-mode={mode} aria-label="Тип доступа">
        {(["login", "register"] as const).map((value) => (
          <button key={value} type="button" onClick={() => setMode(value)} aria-pressed={mode === value}>
            {value === "login" ? "Вход" : "Регистрация"}
          </button>
        ))}
      </div>
      {mode === "login" ? <LoginForm to={from} /> : <RegisterForm to={from} />}
    </AuthFrame>
  );
}

function LoginForm({ to }: { to: string }) {
  const router = useRouter();
  const login = useLogin();
  const [visible, setVisible] = useState(false);
  const { register, handleSubmit, formState } = useForm({ resolver: zodResolver(loginSchema) });

  const onSubmit = handleSubmit((data) => login.mutate(data, { onSuccess: () => router.replace(to) }));

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-4" noValidate>
      <Field label="Email" type="email" placeholder="name@company.ru" autoComplete="email" {...register("email")} error={formState.errors.email?.message} />
      <div className="password-field">
        <Field label="Пароль" type={visible ? "text" : "password"} autoComplete="current-password"
          {...register("password")} error={formState.errors.password?.message} />
        <button type="button" className="icon-button" aria-label={visible ? "Скрыть пароль" : "Показать пароль"}
          onClick={() => setVisible((previous) => !previous)}>
          {visible ? <EyeOff size={17} aria-hidden /> : <Eye size={17} aria-hidden />}
        </button>
      </div>
      {login.error && <p className="error text-sm" role="alert">{login.error.message}</p>}
      <SubmitButton pending={login.isPending}>Войти</SubmitButton>
    </form>
  );
}

function RegisterForm({ to }: { to: string }) {
  const router = useRouter();
  const signup = useRegister();
  const { register, handleSubmit, formState } = useForm({ resolver: zodResolver(registerSchema) });
  const e = formState.errors;

  const onSubmit = handleSubmit((data) => signup.mutate(data, { onSuccess: () => router.replace(to) }));

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-4" noValidate>
      <Field label="Компания" {...register("company_name")} error={e.company_name?.message} />
      <Field label="Ваше имя" autoComplete="name" {...register("name")} error={e.name?.message} />
      <Field label="Email" type="email" placeholder="name@company.ru" autoComplete="email" {...register("email")} error={e.email?.message} />
      <Field
        label="Пароль"
        type="password"
        autoComplete="new-password"
        {...register("password")}
        error={e.password?.message}
      />
      {signup.error && <p className="error text-sm" role="alert">{signup.error.message}</p>}
      <SubmitButton pending={signup.isPending}>Создать компанию</SubmitButton>
    </form>
  );
}
