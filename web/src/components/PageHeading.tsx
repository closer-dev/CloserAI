import Artwork, { type ArtworkName } from "./Artwork";

export default function PageHeading({ title, description, artwork }: {
  title: string;
  description: string;
  artwork: ArtworkName;
}) {
  return (
    <header className="page-heading">
      <Artwork name={artwork} />
      <div>
        <h1>{title}</h1>
        <p>{description}</p>
      </div>
    </header>
  );
}
