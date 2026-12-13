"use client";

import type { ReactNode } from "react";
import Brand from "./Brand";
import GlassScene from "./GlassScene";

export default function AuthFrame({ children }: { children: ReactNode }) {
  return (
    <main className="auth">
      <section className="auth-visual" aria-label="CloserAI">
        <Brand />
        <GlassScene />
        <div className="auth-caption">
          <p>Всегда <em>на связи</em></p>
          <span>Бот и команда отвечают клиентам в Telegram из одного кабинета.</span>
        </div>
      </section>
      <div className="auth-content">
        <div className="auth-form-wrap">{children}</div>
      </div>
    </main>
  );
}
