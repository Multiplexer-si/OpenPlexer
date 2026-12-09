import { DatabaseSync } from "node:sqlite";
import { expect, test } from "vitest";
import { schemaMigrations } from "../src/storage";

test("the claim receipt migration can be reapplied to existing receipts", () => {
  using db = new DatabaseSync(":memory:");
  const migration = schemaMigrations.at(-1);
  if (!migration) throw new Error("Missing claim receipt migration");
  for (const { sql } of schemaMigrations) db.exec(sql);
  db.exec(`INSERT INTO claim_receipts (room_id, member_id, key, request_json, response_json, expires_at_ms)
    VALUES ('demo', 'member', 'write', '{}', '{"original":true}', 1200)`);

  db.exec(migration.sql);

  expect(migration.version).toBe(7);
  expect(db.prepare("SELECT * FROM claim_receipts").all()).toEqual([{
    room_id: "demo", member_id: "member", key: "write", request_json: "{}",
    response_json: '{"original":true}', expires_at_ms: 1200,
  }]);
  expect(db.prepare("PRAGMA index_info(claim_receipts_expiry)").all().map(({ name }) => name)).toEqual(["expires_at_ms"]);
});
