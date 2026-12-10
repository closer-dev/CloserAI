import type { ReactNode } from "react";
import Brand from "./Brand";
import RibbonScene from "./RibbonScene";

export default function AuthFrame({ children }: { children: ReactNode }) {
  return (
    <main className="auth-layout">
      <aside className="auth-art" aria-label="О платформе CloserAI">
        <Brand />
        <RibbonScene />
        <div className="auth-art-copy">
          <h2>Поддержка<br /><em>ближе к людям.</em></h2>
          <p>Диалоги в Telegram, знания команды и помощь оператора в одном пространстве.</p>
        </div>
      </aside>
      <section className="auth-stage"><div className="auth-form-wrap">{children}</div></section>
    </main>
  );
}
