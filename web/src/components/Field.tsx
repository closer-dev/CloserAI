import type { InputHTMLAttributes, Ref } from "react";

interface Props extends InputHTMLAttributes<HTMLInputElement> {
  label: string;
  error?: string;
  ref?: Ref<HTMLInputElement>;
}

export default function Field({ label, error, className = "", ...input }: Props) {
  return (
    <label className="form-field">
      <span>{label}</span>
      <input {...input} aria-invalid={!!error} className={`control ${className}`} />
      {error && <span className="error text-xs">{error}</span>}
    </label>
  );
}
