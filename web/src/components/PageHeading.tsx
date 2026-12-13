import type { ComponentType, ReactNode } from "react";

export default function PageHeading({ section, title, description, icon: Icon, children }: {
  section: string;
  title: string;
  description: string;
  icon: ComponentType<{ size?: number; strokeWidth?: number; "aria-hidden"?: boolean }>;
  children?: ReactNode;
}) {
  return (
    <header className="page-heading">
      <div>
        <div className="section-label"><Icon size={16} strokeWidth={1.8} aria-hidden />{section}</div>
        <h1>{title}</h1>
        <p>{description}</p>
      </div>
      {children}
    </header>
  );
}
