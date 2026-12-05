export default function SubmitButton({ pending, children }: { pending: boolean; children: string }) {
  return <button type="submit" disabled={pending} className="button button-primary">{pending ? "Подождите…" : children}</button>;
}
