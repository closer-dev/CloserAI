"use client";

import { useRef, useState, type FormEvent } from "react";
import { FileText, UploadCloud, X } from "lucide-react";

interface Props {
  pending: boolean;
  onUpload: (body: FormData, done: () => void) => void;
}

export default function DocumentUpload({ pending, onUpload }: Props) {
  const input = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<File | null>(null);
  const [error, setError] = useState("");
  const [dragging, setDragging] = useState(false);

  function choose(files: FileList | null) {
    if (pending || !files?.length) return;
    const candidate = files[0];
    let message = "";
    if (files.length > 1) message = "Выберите один документ за раз.";
    else if (!/\.(pdf|txt|md|docx)$/i.test(candidate.name)) message = "Выберите файл PDF, TXT, MD или DOCX.";
    else if (!candidate.size) message = "Файл пуст. Выберите документ с текстом.";
    else if (candidate.size > 10 * 1024 * 1024) message = "Файл больше 10 МБ.";
    setError(message);
    setFile(message ? null : candidate);
    if (input.current) input.current.value = "";
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!file || pending) return;
    const body = new FormData();
    body.set("file", file);
    onUpload(body, () => setFile(null));
  }

  return (
    <form className="upload-zone" onSubmit={submit}>
      <div className="drop-target" data-dragging={dragging}
        onDragOver={(event) => { event.preventDefault(); if (!pending) setDragging(true); }}
        onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false); }}
        onDrop={(event) => { event.preventDefault(); setDragging(false); choose(event.dataTransfer.files); }}>
        <input ref={input} id="knowledge-file" type="file" accept=".pdf,.txt,.md,.docx"
          disabled={pending} aria-describedby="upload-formats" onChange={(event) => choose(event.target.files)} />
        <label htmlFor="knowledge-file">
          <span className="upload-icon">{file ? <FileText size={23} aria-hidden /> : <UploadCloud size={23} aria-hidden />}</span>
          <strong>{file ? file.name : "Выбрать документ"}</strong>
          <span>{file ? `${Math.ceil(file.size / 1024)} КБ · Нажмите, чтобы заменить` : "или перетащите его сюда"}</span>
        </label>
      </div>
      <p className="upload-formats" id="upload-formats">PDF, TXT, MD, DOCX · до 10 МБ</p>
      {error && <p className="error text-sm" role="alert">{error}</p>}
      {file && <div className="upload-actions">
        <button disabled={pending} className="button button-primary">{pending ? "Загружаем…" : "Загрузить"}</button>
        <button type="button" className="icon-button" disabled={pending} aria-label="Убрать выбранный файл" onClick={() => setFile(null)}><X size={16} aria-hidden /></button>
      </div>}
    </form>
  );
}
