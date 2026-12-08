import assert from "node:assert/strict";
import test from "node:test";
import { composerMode, mergeMessages, nearLatest } from "../src/chat-ui.ts";
import { handoffExplanation, uploadProblem } from "../src/knowledge-ui.ts";

test("knowledge upload accepts the supported formats and enforces the file limit", () => {
  for (const name of ["Returns.MD", "rules.txt", "Guide.PDF", "Delivery.docx"]) {
    assert.equal(uploadProblem([{ name, size: 10 * 1024 * 1024 }]), "");
  }
  assert.match(uploadProblem([{ name: "rules.txt", size: 1 }, { name: "guide.pdf", size: 1 }]), /один документ/);
  assert.match(uploadProblem([{ name: "rules.txt.jpg", size: 1 }]), /PDF, TXT, MD или DOCX/);
  assert.match(uploadProblem([{ name: "rules.txt", size: 0 }]), /пуст/);
  assert.match(uploadProblem([{ name: "rules.txt", size: 10 * 1024 * 1024 + 1 }]), /10 МБ/);
});

test("sandbox distinguishes a search outage, a generation outage and a missing answer", () => {
  assert.match(handoffExplanation("model_unavailable", "search").heading, /Поиск/);
  assert.match(handoffExplanation("model_unavailable", "generation").heading, /Модель ответа/);
  assert.match(handoffExplanation("no_relevant_context").detail, /добавьте документ/);
  assert.match(handoffExplanation("operator_requested").detail, /Клиент попросил/);
});

test("web composer follows assignment and stays closed after closing a conversation", () => {
  assert.equal(composerMode("bot", true), "take");
  assert.equal(composerMode("waiting_operator", true), "take");
  assert.equal(composerMode("operator", false), "assigned");
  assert.equal(composerMode("operator", true), "write");
  assert.equal(composerMode("closed", true), "closed");
});

test("an overlapping previous page never duplicates or reorders chat messages", () => {
  assert.deepEqual(mergeMessages([{ id: 2, text: "old snapshot" }, { id: 1, text: "first" }], [
    { id: 5, text: "last" }, { id: 2, text: "latest snapshot" },
  ]), [{ id: 1, text: "first" }, { id: 2, text: "latest snapshot" }, { id: 5, text: "last" }]);
});

test("chat follows recent messages only for someone already at the bottom", () => {
  assert.equal(nearLatest({ scrollTop: 652, scrollHeight: 1000, clientHeight: 300 }), true);
  assert.equal(nearLatest({ scrollTop: 651, scrollHeight: 1000, clientHeight: 300 }), false);
  assert.equal(nearLatest({ scrollTop: 0, scrollHeight: 200, clientHeight: 300 }), true);
});
