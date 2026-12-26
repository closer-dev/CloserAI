const paths = {
  tickets: <><path className="tint" d="M3 5h18v5a2 2 0 0 0 0 4v5H3v-5a2 2 0 0 0 0-4Z"/><path d="M14 5v2m0 4v2m0 4v2"/></>,
  work: <><rect className="tint" x="3" y="4" width="18" height="17" rx="4"/><path d="M8 2v4m8-4v4M3 9h18M8 14l3 3 5-5"/></>,
  operations: <><path className="tint" d="M3 11V7a4 4 0 0 1 4-4h10a4 4 0 0 1 4 4v10a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4z"/><path d="M1 12h6l3-5 4 10 3-5h6"/></>,
  messages: <>
    <path d="M8 15v1a3 3 0 0 0 3 3h5l4 2.5V19a2 2 0 0 0 2-2v-6a3 3 0 0 0-3-3h-2" />
    <path className="tint" d="M6 3.5h7a4 4 0 0 1 4 4v3a4 4 0 0 1-4 4H8L4 17v-3a4 4 0 0 1-2-3.5v-3a4 4 0 0 1 4-4Z" />
    <path d="M6.6 9h.1m2.8 0h.1m2.8 0h.1" strokeWidth="2.1" />
  </>,
  knowledge: <>
    <path d="M3 12V6.5a2 2 0 0 1 2-2h4l2.4 2.4h6.1A2.5 2.5 0 0 1 20 9.4v.6"/>
    <path className="tint" d="M4.2 10H20a1.8 1.8 0 0 1 1.8 2.1l-.8 5.7a2.8 2.8 0 0 1-2.8 2.4H5.8A2.8 2.8 0 0 1 3 17.8l-.7-5.7A1.8 1.8 0 0 1 4.2 10Z"/>
    <path d="M9.5 14h5" />
  </>,
  bot: <>
    <rect className="tint" x="3.5" y="6.7" width="17" height="13.4" rx="5.4"/>
    <path d="M12 6V3.5m-3.2 8.3v2.4m6.4-2.4v2.4M1.5 12.4v2m21-2v2"/><circle cx="12" cy="3.3" r=".8"/>
  </>,
  team: <>
    <circle className="tint" cx="9" cy="8" r="3.7"/>
    <path className="tint" d="M2.3 18.5c.3-2.9 3.1-4.5 6.7-4.5s6.4 1.6 6.7 4.5c.1 1-.7 1.6-1.7 1.6H4c-1 0-1.8-.6-1.7-1.6Z" />
    <path d="M16 5a3.2 3.2 0 0 1 0 6.4m1.6 3c2.6.7 4 2.1 4.1 4.1.1 1-.6 1.5-1.5 1.5H19"/>
  </>,
  account: <>
    <circle className="tint" cx="12" cy="8" r="4.3"/>
    <path className="tint" d="M4.5 19.1C5 16 8.1 14.6 12 14.6s7 1.4 7.5 4.5c.2 1-.7 1.6-1.6 1.6H6.1c-.9 0-1.8-.6-1.6-1.6Z"/>
  </>,
};

export default function NavIcon({ name }: { name: keyof typeof paths }) {
  return <svg className="nav-icon" viewBox="0 0 24 24" width="21" height="21" fill="none"
    stroke="currentColor" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" aria-hidden>{paths[name]}</svg>;
}
