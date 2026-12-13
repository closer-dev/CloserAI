import { useId, useRef, type ReactNode } from "react";
import { Globe2, Trash2 } from "lucide-react";

type Props = {
  children: ReactNode;
  title: string;
  message: string;
  action: string;
  onConfirm: () => void;
  danger?: boolean;
  disabled?: boolean;
};

export default function ConfirmAction({ children, title, message, action, onConfirm, danger, disabled }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const id = useId();
  const Icon = danger ? Trash2 : Globe2;

  return (
    <>
      <button className={`action-link${danger ? " danger" : ""}`} type="button" aria-haspopup="dialog"
        disabled={disabled} onClick={() => dialog.current?.showModal()}>
        <Icon size={15} aria-hidden />{children}
      </button>
      <dialog className="confirm-dialog" ref={dialog} aria-labelledby={id} aria-describedby={id + "-message"}
        onClick={(event) => { if (event.target === event.currentTarget) dialog.current?.close(); }}>
        <div>
          <span className={`summary-icon ${danger ? "tone-red" : "tone-violet"}`}><Icon size={22} aria-hidden /></span>
          <h2 id={id}>{title}</h2>
          <p id={id + "-message"}>{message}</p>
          <div className="confirm-actions">
            <button type="button" className="button button-secondary" onClick={() => dialog.current?.close()}>Отмена</button>
            <button type="button" className={`button button-primary${danger ? " destructive" : ""}`}
              disabled={disabled} onClick={() => {
                dialog.current?.close();
                onConfirm();
              }}>{action}</button>
          </div>
        </div>
      </dialog>
    </>
  );
}
