"use client";

import { useId, useState, type InputHTMLAttributes, type Ref } from "react";
import { Eye, EyeOff } from "lucide-react";

interface Props extends InputHTMLAttributes<HTMLInputElement> {
  label: string;
  error?: string;
  ref?: Ref<HTMLInputElement>;
}

export default function Field({ label, error, className = "", id, type, ...input }: Props) {
  const generated = useId();
  const fieldId = id ?? generated;
  const description = [input["aria-describedby"], error && fieldId + "-error"].filter(Boolean).join(" ");
  const password = type === "password" && input.autoComplete !== "off";
  const [visible, setVisible] = useState(false);

  return (
    <div className="form-field">
      <label htmlFor={fieldId}>{label}</label>
      <div className={password ? "password-field" : undefined}>
        <input {...input} type={password && visible ? "text" : type} id={fieldId} aria-invalid={!!error}
          aria-describedby={description || undefined} className={`control ${className}`} />
        {password && (
          <button type="button" className="icon-button" aria-controls={fieldId}
            aria-label={visible ? "Скрыть пароль" : "Показать пароль"} onClick={() => setVisible(!visible)}>
            {visible ? <EyeOff size={18} aria-hidden /> : <Eye size={18} aria-hidden />}
          </button>
        )}
      </div>
      {error && <span id={fieldId + "-error"} className="error text-xs">{error}</span>}
    </div>
  );
}
