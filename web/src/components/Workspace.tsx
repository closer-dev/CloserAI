"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { BookOpen, Bot, LogOut, MessagesSquare, Users, UserRound } from "lucide-react";
import { useLogout, useMe, useTenant } from "../api/auth";
import RequireAuth, { SessionRedirect } from "./RequireAuth";
import Brand from "./Brand";

const nav = [
  { href: "/", label: "Диалоги", icon: MessagesSquare },
  { href: "/knowledge/", label: "База знаний", icon: BookOpen },
  { href: "/settings/", label: "Боты", icon: Bot, ownerOnly: true },
  { href: "/team/", label: "Команда", icon: Users, ownerOnly: true },
  { href: "/account/", label: "Аккаунт", icon: UserRound },
];

export default function Workspace({ children }: { children: ReactNode }) {
  return <RequireAuth><WorkspaceLayout>{children}</WorkspaceLayout></RequireAuth>;
}

function WorkspaceLayout({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const router = useRouter();
  const { data: user } = useMe();
  const { data: tenant } = useTenant();
  const logout = useLogout();
  const initials = user?.name.trim().split(/\s+/).slice(0, 2).map((part) => part[0]).join("").toUpperCase() || "CA";
  const active = nav.find((item) => item.href.replace(/\/$/, "") === pathname.replace(/\/$/, "")) ?? nav[0];

  if (active.ownerOnly && user?.role !== "owner") return <SessionRedirect href="/" />;
  const visibleNav = nav.filter((item) => !item.ownerOnly || user?.role === "owner");

  return (
    <div className="workspace">
      <aside className="sidebar">
        <Link href="/" className="sidebar-brand" aria-label="CloserAI – диалоги"><Brand /></Link>
        <div className="workspace-name" title={tenant?.name}>{tenant?.name ?? "Рабочее пространство"}</div>
        <nav className="sidebar-nav" aria-label="Разделы платформы">
          {visibleNav.map(({ href, label, icon: Icon }) => (
            <Link key={href} href={href} aria-current={active.href === href ? "page" : undefined}>
              <Icon size={18} strokeWidth={1.75} aria-hidden="true" />
              <span>{label}</span>
            </Link>
          ))}
        </nav>
        <div className="account">
          <span className="account-avatar" aria-hidden="true">{initials}</span>
          <div className="account-text">
            <strong>{user?.name}</strong>
            <span>{user?.role === "owner" ? "Владелец" : "Оператор"}</span>
          </div>
          <button type="button" className="icon-button" disabled={logout.isPending} aria-label="Выйти" title="Выйти"
            onClick={() => logout.mutate(undefined, { onSuccess: () => router.replace("/login/") })}>
            <LogOut size={17} aria-hidden="true" />
          </button>
        </div>
      </aside>
      <main className="workspace-main" id="main-content">{children}</main>
    </div>
  );
}
