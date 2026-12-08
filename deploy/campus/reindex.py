"""Prepare and atomically install fresh embeddings for the campus model switch."""

import json
import math
import os
import subprocess
import sys
from pathlib import Path
from urllib.parse import unquote, urlsplit
from urllib.request import Request, urlopen


def database(dsn):
    uri = urlsplit(dsn)
    environment = {**os.environ, "PGUSER": unquote(uri.username), "PGPASSWORD": unquote(uri.password or "")}
    address = uri._replace(netloc=uri.netloc.rsplit("@", 1)[-1]).geturl()

    def query(sql):
        result = subprocess.run(
            ["psql", "--dbname=" + address, "-XqAt", "-v", "ON_ERROR_STOP=1"],
            input=sql, env=environment, capture_output=True, text=True, check=False,
        )
        if result.returncode:
            raise RuntimeError("database operation failed: " + result.stderr.strip())
        return result.stdout

    return query


def literal(value):
    return "'" + value.replace("'", "''") + "'"


def read_snapshot(query, model):
    doc_filter = "d.embed_model = " + literal(model)
    return json.loads(query(f"""
        SELECT json_build_object(
            'documents', coalesce((SELECT json_agg(
                json_build_object('id', d.id, 'status', d.status, 'updated', d.updated_at) ORDER BY d.id)
                FROM documents d WHERE {doc_filter}), '[]'),
            'chunks', coalesce((SELECT json_agg(
                json_build_object('id', c.id, 'hash', md5(c.content), 'content', c.content,
                                  'original', c.embedding::text) ORDER BY c.id)
                FROM chunks c JOIN documents d ON d.id = c.document_id WHERE {doc_filter}), '[]')
        );
    """))


def prepare(query, before, after, endpoint, destination):
    snapshot = read_snapshot(query, before)
    chunks = snapshot["chunks"]
    for start in range(0, len(chunks), 8):
        batch = chunks[start:start + 8]
        request = Request(endpoint + "/api/embed", data=json.dumps({
            "model": after, "input": [chunk.pop("content") for chunk in batch],
        }).encode(), headers={"Content-Type": "application/json"})
        with urlopen(request, timeout=180) as response:
            vectors = json.load(response)["embeddings"]
        if len(vectors) != len(batch):
            raise ValueError("embedding batch size changed")
        for chunk, vector in zip(batch, vectors):
            if len(vector) != 1024 or not all(math.isfinite(value) for value in vector) or not any(vector):
                raise ValueError("invalid embedding")
            chunk["replacement"] = json.dumps(vector, separators=(",", ":"))
    with destination.open("x") as output:
        json.dump({"before": before, "after": after, **snapshot}, output)
    print(f"Prepared {len(chunks)} vectors for {len(snapshot['documents'])} documents.")


def install(query, snapshot):
    before, after = map(literal, (snapshot["before"], snapshot["after"]))
    docs = "".join(f"{row['id']}\t{row['status']}\t{row['updated']}\n" for row in snapshot["documents"])
    chunks = "".join(f"{row['id']}\t{row['hash']}\t{row['original']}\t{row['replacement']}\n" for row in snapshot["chunks"])
    query(f"""
        BEGIN;
        LOCK TABLE documents, chunks IN SHARE ROW EXCLUSIVE MODE;
        CREATE TEMP TABLE expected_docs (id uuid PRIMARY KEY, status text, updated_at timestamptz);
        COPY expected_docs FROM STDIN;
{docs}\\.
        CREATE TEMP TABLE expected_chunks (id bigint PRIMARY KEY, hash text, original vector(1024), replacement vector(1024));
        COPY expected_chunks FROM STDIN;
{chunks}\\.
        DO $check$
        BEGIN
            IF (SELECT count(*) FROM documents WHERE embed_model = {before}) <> (SELECT count(*) FROM expected_docs)
                OR EXISTS (
                    SELECT 1 FROM expected_docs s LEFT JOIN documents d ON d.id = s.id
                    WHERE d.id IS NULL OR d.embed_model <> {before}
                       OR d.status <> s.status OR d.updated_at <> s.updated_at
                )
                OR (SELECT count(*) FROM chunks c JOIN expected_docs d ON d.id = c.document_id) <> (SELECT count(*) FROM expected_chunks)
                OR EXISTS (
                    SELECT 1 FROM expected_chunks s
                    LEFT JOIN chunks c ON c.id = s.id
                    LEFT JOIN expected_docs d ON d.id = c.document_id
                    WHERE d.id IS NULL OR md5(c.content) <> s.hash OR c.embedding <> s.original
                )
            THEN RAISE EXCEPTION 'knowledge changed after preparation; take a fresh snapshot';
            END IF;
        END
        $check$;
        UPDATE chunks c SET embedding = s.replacement FROM expected_chunks s WHERE c.id = s.id;
        UPDATE documents d SET embed_model = {after} FROM expected_docs s WHERE s.id = d.id;
        COMMIT;
    """)
    print(f"Installed {len(snapshot['chunks'])} vectors atomically.")


def main():
    os.umask(0o077)
    command, runtime_dir, *args = sys.argv[1:]
    runtime = Path(runtime_dir)
    config = json.loads((runtime / "settings.json").read_text())["environment"]
    query = database(config["DATABASE_URL"])
    if command == "prepare":
        before, after, endpoint, destination = args
        prepare(query, before, after, endpoint, Path(destination))
    elif command in ("install", "restore"):
        snapshot = json.loads(Path(args[0]).read_text())
        if command == "restore":
            snapshot["before"], snapshot["after"] = snapshot["after"], snapshot["before"]
            for chunk in snapshot["chunks"]:
                chunk["original"], chunk["replacement"] = chunk["replacement"], chunk["original"]
        install(query, snapshot)
    else:
        raise ValueError("expected prepare, install or restore")


if __name__ == "__main__":
    main()
