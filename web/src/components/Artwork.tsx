export type ArtworkName = "messages" | "bot" | "headset" | "queue" | "done" | "knowledge" | "team" | "account";

export default function Artwork({ name }: { name: ArtworkName }) {
  return <img className="artwork" src={`/icons/${name}.webp`} alt="" draggable={false} width={96} height={96} />;
}
