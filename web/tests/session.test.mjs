import assert from "node:assert/strict";
import test from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { replaceSession } from "../src/api/session.ts";

test("session replacement updates every observer and removes private cached data", () => {
  for (const next of [null, { id: "next-user" }]) {
    const client = new QueryClient();
    client.setQueryData(["me"], { id: "old-user" });
    client.setQueryData(["users"], [{ email: "private@example.com" }]);
    client.getMutationCache().build(client, { mutationKey: ["private-mutation"] });
    const changes = [[], []];
    const observers = changes.map(() => new QueryObserver(client, { queryKey: ["me"], enabled: false }));
    const stop = observers.map((observer, index) => observer.subscribe(result => changes[index].push(result.data)));
    replaceSession(client, next);
    for (const observer of observers) assert.deepEqual(observer.getCurrentResult().data, next);
    for (const events of changes) assert.deepEqual(events.at(-1), next);
    assert.equal(client.getQueryData(["users"]), undefined);
    assert.equal(client.getMutationCache().getAll().length, 0);
    stop.forEach(unsubscribe => unsubscribe());
    client.clear();
  }
});

test("an in-flight profile response cannot restore a session after logout", async () => {
  const client = new QueryClient();
  client.setQueryData(["me"], { id: "old-user" });
  let release;
  const response = new Promise(resolve => { release = resolve; });
  const pending = client.fetchQuery({ queryKey: ["me"], queryFn: () => response });
  replaceSession(client, null);
  release({ id: "old-user" });
  await pending.catch(() => {});
  assert.equal(client.getQueryData(["me"]), null);
  client.clear();
});
