"use client";

import { useId, useState } from "react";
import type { UseFormRegisterReturn } from "react-hook-form";

export default function CodeField({ registration, error }: { registration: UseFormRegisterReturn; error?: string }) {
  const id = useId();
  const [value, setValue] = useState("");
  const [cursor, setCursor] = useState(0);
  return (
    <div className="form-field">
      <label htmlFor={id}>Код из письма</label>
      <div className="otp-field">
        <input {...registration} id={id} type="text" inputMode="numeric" autoComplete="one-time-code"
          maxLength={6} autoFocus aria-invalid={!!error} aria-describedby={error ? id + "-error" : undefined}
          value={value} onChange={(event) => {
            event.target.value = event.target.value.replace(/[^0-9]/g, "");
            setValue(event.target.value);
            setCursor(event.target.selectionStart ?? 0);
            void registration.onChange(event);
          }} onSelect={(event) => setCursor(event.currentTarget.selectionStart ?? 0)} />
        {Array.from({ length: 6 }, (_, index) => (
          <span key={index} aria-hidden="true" data-active={index === Math.min(cursor, 5)}>{value[index] || "·"}</span>
        ))}
      </div>
      {error && <span id={id + "-error"} className="error text-xs">{error}</span>}
    </div>
  );
}
