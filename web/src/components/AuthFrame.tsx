import { BookOpen, MessagesSquare, Send } from "lucide-react";
import type { ReactNode } from "react";
import Brand from "./Brand";

export default function AuthFrame({ children }: { children: ReactNode }) {
  return (
    <main className="auth-layout">
      <aside className="auth-art" aria-label="О платформе CloserAI">
        <Brand />
        <div className="auth-orbit" aria-hidden="true"><i /><i /><i /><b /></div>
        <div className="auth-art-copy">
          <h2>Поддержка<br />ближе к клиентам<span>.</span></h2>
          <p>Ответы из базы знаний и живые диалоги с клиентами в одном рабочем пространстве.</p>
          <ul className="auth-features">
            <li><MessagesSquare size={15} aria-hidden />Диалоги</li>
            <li><BookOpen size={15} aria-hidden />Документы</li>
            <li><Send size={14} aria-hidden />Telegram</li>
          </ul>
        </div>
      </aside>
      <section className="auth-stage"><div className="auth-form-wrap">{children}</div></section>
    </main>
  );
}
