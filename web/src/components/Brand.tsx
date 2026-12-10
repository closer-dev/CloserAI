import { Aperture } from "lucide-react";

export default function Brand() {
  return (
    <span className="brand">
      <span className="brand-mark"><Aperture aria-hidden="true" size={20} strokeWidth={2} /></span>
      <span>Closer<span className="brand-ai">AI</span></span>
    </span>
  );
}
