import type { QueryClient } from "@tanstack/react-query";

export function replaceSession<T>(client: QueryClient, user: T | null) {
  // Keep the observed session query: clear() detaches its observers, leaving
  // mounted auth guards with the previous identity even after setQueryData.
  void client.cancelQueries();
  client.removeQueries({ predicate: (query) => query.queryKey[0] !== "me" });
  client.getMutationCache().clear();
  client.setQueryData(["me"], user);
}
