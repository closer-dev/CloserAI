import type { Metadata } from "next";
import type { ReactNode } from "react";
import "@fontsource-variable/onest";
import "@fontsource/lora/cyrillic-400-italic.css";
import "@fontsource/lora/latin-400-italic.css";
import "../index.css";
import Providers from "./providers";

export const metadata: Metadata = {
  title: { default: "CloserAI", template: "%s · CloserAI" },
  icons: { icon: "/mark.svg" },
  description: "Рабочее пространство клиентской поддержки",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="ru">
      <body><Providers>{children}</Providers></body>
    </html>
  );
}
