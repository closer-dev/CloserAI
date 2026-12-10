import { useId, type InputHTMLAttributes, type Ref } from "react";

interface Props extends InputHTMLAttributes<HTMLInputElement> {
  label: string;
  error?: string;
  ref?: Ref<HTMLInputElement>;
}

export default function Field({ label, error, className = "", id, ...input }: Props) {
  const generated = useId();
  const fieldId = id ?? generated;
  const description = [input["aria-describedby"], error && fieldId + "-error"].filter(Boolean).join(" ");
  return (
    <div className="form-field">
      <label htmlFor={fieldId}>{label}</label>
      <input {...input} id={fieldId} aria-invalid={!!error} aria-describedby={description || undefined} className={`control ${className}`} />
      {error && <span id={fieldId + "-error"} className="error text-xs">{error}</span>}
    </div>
  );
}
