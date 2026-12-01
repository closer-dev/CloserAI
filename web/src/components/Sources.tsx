export interface Source {
  chunk_id: number;
  title: string;
  section?: string;
  content: string;
  similarity: number;
  rrf_score: number;
}

export default function Sources({ sources }: { sources?: Source[] }) {
  if (!sources?.length) return null;

  return (
    <details className="mt-3 border-t border-current/15 pt-2">
      <summary className="cursor-pointer text-xs font-semibold">Источники · {sources.length}</summary>
      <ol className="mt-2 space-y-2">
        {sources.map((source, index) => (
          <li key={source.chunk_id} className="rounded-xl bg-white/80 p-3 text-sm text-slate-800">
            <div className="flex flex-wrap justify-between gap-1 font-medium">
              <span>[{index + 1}] {source.title}</span>
              <span className="text-xs text-slate-500">Близость {source.similarity.toFixed(2)} · RRF {source.rrf_score.toFixed(3)}</span>
            </div>
            {source.section && <div className="text-xs text-slate-500">{source.section}</div>}
            <p className="mt-1 max-h-36 overflow-auto whitespace-pre-wrap break-words">{source.content}</p>
          </li>
        ))}
      </ol>
    </details>
  );
}
