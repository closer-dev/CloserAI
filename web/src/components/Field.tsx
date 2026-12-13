"use client";

import { useId, useState, type InputHTMLAttributes, type Ref } from "react";
import { Eye, EyeOff, Mail, LockKeyhole, Building2, UserRound } from "lucide-react";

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
  const Icon = type === "password" ? LockKeyhole : type === "email" ? Mail : input.name === "company_name" ? Building2 : UserRound;
  const [visible, setVisible] = useState(false);

  return (
    <div className="form-field">
      <label htmlFor={fieldId}>{label}</label>
      <div className={password ? "field-control password-field" : "field-control"}>
        <Icon size={19} strokeWidth={1.7} className="field-icon" aria-hidden />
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
