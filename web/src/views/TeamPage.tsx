"use client";

import { Users, UserPlus } from "lucide-react";
import PageHeading from "../components/PageHeading";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { useCreateUser, useMe, useUsers } from "../api/auth";
import Field from "../components/Field";
import SubmitButton from "../components/SubmitButton";

const roleLabel = { owner: "Владелец", operator: "Оператор" } as const;

const schema = z.object({
  name: z.string().trim().min(1, "Укажите имя").max(200),
  email: z.email("Введите корректный email"),
  password: z.string().min(8, "Минимум 8 символов").max(72, "Максимум 72 символа"),
  role: z.enum(["operator", "owner"]),
});

export default function TeamPage() {
  const me = useMe();
  const users = useUsers();

  return (
    <div className="page-wrap">
      <PageHeading section="Доступ" title="Команда" description="Участники рабочего пространства и их роли в поддержке." icon={Users} />
      <div className="panel team-directory">
        <table className="team-table w-full text-sm">
          <thead className="table-head">
            <tr>
              <th scope="col" className="px-4 py-2 font-medium">Имя</th>
              <th scope="col" className="px-4 py-2 font-medium">Email</th>
              <th scope="col" className="px-4 py-2 font-medium">Роль</th>
            </tr>
          </thead>
          <tbody>
            {users.isPending && (
              <tr>
                <td colSpan={3} className="px-4 py-3 text-gray-500">
                  Загрузка…
                </td>
              </tr>
            )}
            {users.isError && <tr><td colSpan={3} className="panel-feedback error" role="alert">{users.error.message}</td></tr>}
            {users.data?.map((u) => (
              <tr key={u.id} className="table-row">
                <td className="px-4 py-2">{u.name}</td>
                <td className="px-4 py-2">{u.email}</td>
                <td className="px-4 py-2"><span className={`status-pill tone-${u.role === "owner" ? "violet" : "neutral"}`}>{roleLabel[u.role]}</span></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {me.data?.role === "owner" && <InviteForm />}
    </div>
  );
}

function InviteForm() {
  const create = useCreateUser();
  const { register, handleSubmit, formState, reset } = useForm({
    resolver: zodResolver(schema),
    defaultValues: { role: "operator" as const },
  });
  const e = formState.errors;

  const onSubmit = handleSubmit((data) => create.mutate(data, { onSuccess: () => reset() }));

  return (
    <form onSubmit={onSubmit} className="panel content-card mt-5" noValidate>
      <div className="card-heading mb-4"><span className="summary-icon tone-violet"><UserPlus size={19} aria-hidden /></span><div><h2>Добавить сотрудника</h2><p>Задайте временный пароль и передайте его сотруднику.</p></div></div>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Имя" {...register("name")} error={e.name?.message} />
        <Field label="Email" type="email" {...register("email")} error={e.email?.message} />
        <Field label="Временный пароль" type="password" autoComplete="new-password" {...register("password")} error={e.password?.message} />
        <label className="flex flex-col gap-1 text-sm">
          <span className="font-medium text-gray-700">Роль</span>
          <select {...register("role")} className="control">
            <option value="operator">Оператор</option>
            <option value="owner">Владелец</option>
          </select>
        </label>
      </div>
      {create.error && <p className="mt-3 text-sm text-red-600">{create.error.message}</p>}
      {create.isSuccess && <p className="mt-3 text-sm text-green-700">Сотрудник добавлен</p>}
      <div className="mt-4">
        <SubmitButton pending={create.isPending}>Добавить</SubmitButton>
      </div>
    </form>
  );
}
