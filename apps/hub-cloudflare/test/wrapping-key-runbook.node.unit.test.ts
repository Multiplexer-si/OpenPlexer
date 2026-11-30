import { spawnSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { URL } from "node:url";
import { expect, test } from "vitest";

test("the overlapping rotation runbook restores V1 from the original secret file", () => {
  const guide = readFileSync(new URL("../../../docs/cloudflare.md", import.meta.url), "utf8");
  const recovery = guide.match(/^#### Restore a deleted wrapping secret\n\n[^#]+?^```sh\n([\s\S]*?)^```$/m)?.[1];
  if (!recovery) throw new Error("Missing command to restore a deleted wrapping secret");

  const credentials = mkdtempSync(join(tmpdir(), "openplexer-wrap-recovery."));
  try {
    const original = randomBytes(32).toString("hex") + "\n";
    writeFileSync(join(credentials, "wrap-key-v1"), original, { mode: 0o600 });
    const result = spawnSync("bash", ["-euc", `
      credentials=$1
      npx() {
        [ "$#" -eq 4 ] && [ "$*" = 'wrangler secret put WRAP_KEY_V1' ] || return 1
        umask 077
        cat > "$credentials/restored-v1"
      }
      ${recovery}
    `, "wrap-recovery", credentials], {
      cwd: credentials, env: { PATH: process.env.PATH, HOME: credentials }, timeout: 5_000,
    });
    expect(result.error).toBeUndefined();
    expect(result.status).toBe(0);
    expect(readFileSync(join(credentials, "restored-v1"), "utf8") === original).toBe(true);
  } finally {
    rmSync(credentials, { recursive: true, force: true });
  }
});
