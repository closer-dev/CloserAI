"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { LogOut, Moon, Sun, Menu, X } from "lucide-react";
import { useLogout, useMe, useTenant } from "../api/auth";
import RequireAuth, { SessionRedirect } from "./RequireAuth";
import Brand from "./Brand";
import NavIcon from "./NavIcon";

const nav = [
  { href: "/", label: "Диалоги", icon: "messages" },
  { href: "/work/", label: "Очередь", icon: "work" },
  { href: "/tickets/", label: "Заявки", icon: "tickets" },
  { href: "/knowledge/", label: "База знаний", icon: "knowledge" },
  { href: "/settings/", label: "Боты", icon: "bot", ownerOnly: true },
  { href: "/operations/", label: "Система", icon: "operations", ownerOnly: true },
  { href: "/team/", label: "Команда", icon: "team", ownerOnly: true },
  { href: "/account/", label: "Аккаунт", icon: "account" },
] as const;

export default function Workspace({ children }: { children: ReactNode }) {
  return <RequireAuth><WorkspaceLayout>{children}</WorkspaceLayout></RequireAuth>;
}

function WorkspaceLayout({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const router = useRouter();
  const { data: user } = useMe();
  const { data: tenant } = useTenant();
  const logout = useLogout();
  const [light, setLight] = useState(true);
  const drawer = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    try { setLight(localStorage.getItem("closerai.theme") !== "dark"); } catch { /* Storage disabled. */ }
  }, []);

  function switchTheme() {
    setLight(!light);
    try { localStorage.setItem("closerai.theme", light ? "dark" : "light"); } catch { /* Keep the in-memory preference. */ }
  }

  const initials = user?.name.trim().split(/\s+/).slice(0, 2).map((part) => part[0]).join("").toUpperCase() || "CA";
  const active = nav.find((item) => item.href.replace(/\/$/, "") === pathname.replace(/\/$/, "")) ?? nav[0];
  const allowed = (item: typeof nav[number]) => !("ownerOnly" in item) || user?.role === "owner";
  if (!allowed(active)) return <SessionRedirect href="/" />;
  const themeLabel = light ? "Включить тёмную тему" : "Включить светлую тему";

  const themeButton = (
    <button type="button" className="icon-button" title={themeLabel} aria-label={themeLabel} onClick={switchTheme}>
      {light ? <Moon size={19} aria-hidden /> : <Sun size={20} aria-hidden />}
    </button>
  );

  function navigation(mobile: boolean) {
    const close = () => drawer.current?.close();
    return (
      <>
        <div className="rail-head">
          <Link href="/" onClick={close} aria-label="CloserAI — диалоги"><Brand /></Link>
          {mobile && <button className="icon-button" aria-label="Закрыть меню" onClick={close}><X size={20} /></button>}
        </div>
        <nav className="workspace-nav" aria-label="Разделы платформы">
          {nav.filter(allowed).map(({ href, label, icon }) => (
            <Link key={href} onClick={close} title={label} href={href} aria-current={active.href === href ? "page" : undefined}>
              <NavIcon name={icon} />
              <span>{label}</span>
            </Link>
          ))}
        </nav>
        <div className="rail-footer">
          <Link className="profile-link" href="/account/" onClick={close} aria-label="Мой аккаунт">
            <span className="account-avatar">{initials}</span>
            <span className="account-text">
              <strong>{user?.name}</strong>
              <span>{tenant?.name ?? (user?.role === "owner" ? "Владелец" : "Оператор")}</span>
            </span>
          </Link>
          <div className="rail-actions">
            {themeButton}
            <button type="button" className="icon-button" disabled={logout.isPending} aria-label="Выйти" title="Выйти"
              onClick={() => logout.mutate(undefined, { onSuccess: () => router.replace("/login/") })}>
              <LogOut size={18} aria-hidden />
            </button>
          </div>
        </div>
      </>
    );
  }

  return (
    <div className="workspace" data-theme={light ? "light" : "dark"}>
      <aside className="sidebar">{navigation(false)}</aside>
      <header className="mobile-bar">
        <button className="icon-button" aria-label="Открыть меню" aria-haspopup="dialog" onClick={() => drawer.current?.showModal()}>
          <Menu size={22} />
        </button>
        <Link href="/"><Brand /></Link>
        {themeButton}
      </header>
      <dialog ref={drawer} aria-label="Меню" className="drawer" onClick={(event) => {
        if (event.clientX > event.currentTarget.getBoundingClientRect().right) drawer.current?.close();
      }}>
        {navigation(true)}
      </dialog>
      <main className="workspace-main" id="main-content">{children}</main>
    </div>
  );
}
