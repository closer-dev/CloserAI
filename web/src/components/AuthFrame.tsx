import { useEffect, useRef, useState, type ReactNode } from "react";
import { ArrowUpRight, X } from "lucide-react";
import Brand from "./Brand";
import LiquidOrb from "./LiquidOrb";

type Props = {
  children: ReactNode;
  onModeChange?: (mode: "login" | "register") => void;
  openOnArrival?: boolean;
};

export default function AuthFrame({ children, onModeChange, openOnArrival = false }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(openOnArrival);

  useEffect(() => {
    if (!open || !dialog.current) return;
    dialog.current.showModal();
    dialog.current.querySelector("input")?.focus();
  }, [open]);

  if (!onModeChange) {
    return (
      <main className="auth-layout verification">
        <Brand />
        <section className="auth-form-wrap">{children}</section>
      </main>
    );
  }

  function show(mode: "login" | "register") {
    onModeChange?.(mode);
    setOpen(true);
  }

  return (
    <main className="auth-layout">
      <header className="auth-nav">
        <Brand />
        <button className="login-link" type="button" aria-haspopup="dialog" onClick={() => show("login")}>
          Войти <ArrowUpRight size={19} aria-hidden />
        </button>
      </header>
      <div className="hero">
        <h1>Поддержка<br />ближе к людям<span>.</span></h1>
        <p>ИИ отвечает клиентам в Telegram по вашей базе знаний и подключает оператора, когда нужна помощь.</p>
        <button className="hero-action" type="button" aria-haspopup="dialog" onClick={() => show("register")}>
          Начать работу <ArrowUpRight size={23} aria-hidden />
        </button>
      </div>
      <LiquidOrb suspended={open} />
      <dialog ref={dialog} aria-labelledby="auth-title" onClose={() => setOpen(false)}
        onClick={(event) => { if (event.target === event.currentTarget) dialog.current?.close(); }}>
        <div className="auth-form-wrap">
          <button type="button" className="icon-button auth-close" aria-label="Закрыть" onClick={() => dialog.current?.close()}>
            <X size={20} aria-hidden />
          </button>
          {children}
        </div>
      </dialog>
    </main>
  );
}
