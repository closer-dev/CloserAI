"use client";

import { useEffect, type ReactNode } from "react";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useMe } from "../api/auth";

export function SessionRedirect({ href }: { href: string }) {
  const router = useRouter();
  useEffect(() => { router.replace(href); }, [router, href]);
  return <SessionStatus />;
}

export function SessionStatus({ children = "Открываем CloserAI…" }: { children?: ReactNode }) {
  return <div className="session-status" role="status">{children}</div>;
}

export function useReturnPath() {
  const path = useSearchParams().get("next");
  const knownRoutes = ["/tickets", "/work", "/operations", "/knowledge", "/settings", "/team", "/account"];
  const normalized = path?.replace(/\/$/, "") ?? "";
  return knownRoutes.includes(normalized) ? normalized + "/" : "/";
}

export default function RequireAuth({ children }: { children: ReactNode }) {
  const me = useMe();
  const pathname = usePathname();
  const returnTo = pathname === "/" ? "" : `?next=${encodeURIComponent(pathname)}`;

  if (me.isPending) return <SessionStatus />;
  if (me.isError) {
    return <SessionStatus>Не удалось загрузить сессию. <button onClick={() => me.refetch()}>Повторить</button></SessionStatus>;
  }
  if (!me.data) return <SessionRedirect href={`/login/${returnTo}`} />;
  if (!me.data.email_verified) return <SessionRedirect href={`/verify/${returnTo}`} />;
  return children;
}
