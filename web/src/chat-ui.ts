export type ChatStatus = "bot" | "waiting_operator" | "operator" | "closed";

export function composerMode(status: ChatStatus, canManage: boolean) {
  if (status === "closed") return "closed";
  if (status !== "operator") return "take";
  return canManage ? "write" : "assigned";
}

export function nearLatest({ scrollHeight, scrollTop, clientHeight }: {
  scrollHeight: number; scrollTop: number; clientHeight: number;
}) {
  return scrollHeight - scrollTop - clientHeight <= 48;
}

export function mergeMessages<T extends { id: number }>(older: readonly T[], latest: readonly T[]): T[] {
  const merged = new Map(older.map((message) => [message.id, message]));
  for (const message of latest) merged.set(message.id, message);
  return [...merged.values()].sort((a, b) => a.id - b.id);
}
