import { ArrowRight, LoaderCircle } from "lucide-react";

export default function SubmitButton({ pending, children }: { pending: boolean; children: string }) {
  return (
    <button type="submit" disabled={pending} aria-busy={pending} className="button button-primary submit-button">
      {pending ? "Подождите…" : children}
      {pending ? <LoaderCircle size={16} className="pending-spinner" aria-hidden /> : <ArrowRight size={16} aria-hidden />}
    </button>
  );
}
