"use client";

import { useState } from "react";
import { Info, UserPlus, Search } from "lucide-react";
import ActionDialog from "../components/ActionDialog";
import PageHeading from "../components/PageHeading";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { type User, type Role, useCreateUser, useMe, useUsers, useUpdateUser } from "../api/auth";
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
  const [query, setQuery] = useState("");
  const matches = users.data?.filter((person) =>
    [person.name, person.email].some((value) => value.toLowerCase().includes(query.trim().toLowerCase())),
  );
  const ownerCount = users.data?.filter((u) => u.is_active && u.role === "owner").length ?? 0;

  return (
    <div className="page-wrap">
      <PageHeading title="Команда" description="Участники, роли и доступ к рабочему пространству.">
        {me.data?.role === "owner" && <ActionDialog title="Добавить сотрудника">{() => <InviteForm />}</ActionDialog>}
      </PageHeading>
      <div className="panel team-directory">
        <div className="directory-head">
          <h2>Сотрудники <span>{users.data?.length}</span></h2>
          <label className="search-control">
            <Search size={17} aria-hidden />
            <input type="search" placeholder="Имя или почта" aria-label="Поиск сотрудника"
              value={query} onChange={(event) => setQuery(event.target.value)} />
          </label>
        </div>
        <table className="team-table w-full text-sm">
          <thead className="table-head">
            <tr>
              <th scope="col" className="px-4 py-2 font-medium">Имя</th>
              <th scope="col" className="px-4 py-2 font-medium">Email</th>
              <th scope="col" className="px-4 py-2 font-medium">Роль</th>
              <th scope="col" className="px-4 py-2 font-medium">Доступ</th>
              <th scope="col" className="px-4 py-2 font-medium">Действия</th>
            </tr>
          </thead>
          <tbody>
            {users.isPending && (
              <tr>
                <td colSpan={5} className="px-4 py-3 text-gray-500">
                  Загрузка…
                </td>
              </tr>
            )}
            {users.isError && <tr><td colSpan={5} className="panel-feedback error" role="alert">{users.error.message}</td></tr>}
            {matches?.length === 0 && <tr><td colSpan={5} className="panel-feedback">Сотрудники не найдены.</td></tr>}
            {matches?.map((u) => (
              <TeamRow key={`${u.id}:${u.role}:${u.is_active}`} user={u} ownerCount={ownerCount} editable={me.data?.role === "owner"} self={me.data?.id === u.id} />
            ))}
          </tbody>
        </table>
      </div>

      <p className="team-hint"><Info size={16} aria-hidden />Изменение роли или доступа завершает все сессии сотрудника. Последнего активного владельца отключить или понизить нельзя.</p>
    </div>
  );
}

function TeamRow({ user, ownerCount, editable, self }: { user: User; ownerCount: number; editable: boolean; self: boolean }) {
  const update = useUpdateUser();
  const [role, setRole] = useState<Role>(user.role);
  const lastOwner = user.is_active && user.role === "owner" && ownerCount <= 1;
  return (
    <tr className="table-row">
      <td className="member">
        <span className="conversation-avatar" data-hue={user.name.charCodeAt(0) % 5} aria-hidden>
          {user.name.trim().split(/\s+/).slice(0, 2).map(part => part[0]).join("").toUpperCase()}
        </span>
        <span>{user.name}{self && <span className="block text-xs text-gray-500">Это вы</span>}</span>
      </td>
      <td className="px-4 py-2">{user.email}</td>
      <td className="px-4 py-2">
        {editable ? <form onSubmit={(event) => { event.preventDefault(); update.mutate({ id: user.id, role }); }} className="flex flex-col gap-2">
          <select className="control" aria-label={`Роль: ${user.name}`} value={role} disabled={update.isPending || lastOwner} onChange={(event) => setRole(event.target.value as Role)}>
            <option value="operator">Оператор</option><option value="owner">Владелец</option>
          </select>
          {role !== user.role && <button className="button button-secondary" disabled={update.isPending} type="submit">Сохранить роль</button>}
        </form> : roleLabel[user.role]}
      </td>
      <td className="px-4 py-2"><span className={`status-pill tone-${user.is_active ? "green" : "red"}`}>{user.is_active ? "Активен" : "Отключён"}</span></td>
      <td className="px-4 py-2">
        {editable && <button className="button button-secondary" type="button" disabled={update.isPending || lastOwner}
          title={lastOwner ? "Последний активный владелец" : undefined}
          onClick={() => update.mutate({ id: user.id, is_active: !user.is_active })}>
          {update.isPending ? "Сохраняем…" : user.is_active ? "Отключить" : "Включить"}
        </button>}
        {update.error && <p className="mt-2 text-sm text-red-600" role="alert">{update.error.message}</p>}
      </td>
    </tr>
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
    <form onSubmit={onSubmit} className="content-card invitation" noValidate>
      <div className="card-heading mb-4"><span className="summary-icon tone-violet"><UserPlus size={19} aria-hidden /></span><div><h2>Добавить сотрудника</h2><p>Задайте временный пароль и передайте его сотруднику.</p></div></div>
      <div className="invite-fields">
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
