"use client";

import { useRef, useState, type ReactNode } from "react";
import { Plus, X } from "lucide-react";

interface Props {
  title: string;
  children: (close: () => void) => ReactNode;
}

export default function ActionDialog({ title, children }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const close = () => dialog.current?.close();

  return (
    <>
      <button type="button" className="button button-primary" aria-haspopup="dialog" onClick={() => setOpen(true)}>
        <Plus size={18} aria-hidden />{title}
      </button>
      {open && (
        <dialog className="dialog" aria-label={title} ref={(node) => {
          dialog.current = node;
          if (node && !node.open) node.showModal();
        }} onClose={() => setOpen(false)}>
          <button type="button" className="dialog-close icon-button" aria-label="Закрыть окно" onClick={close}>
            <X size={20} />
          </button>
          {children(close)}
        </dialog>
      )}
    </>
  );
}
