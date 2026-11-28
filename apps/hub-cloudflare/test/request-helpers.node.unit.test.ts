import { readdirSync, readFileSync } from "node:fs";
import { URL } from "node:url";
import { expect, test } from "vitest";

const directory = new URL(".", import.meta.url);
const workerTests = readdirSync(directory)
  .filter((name) => name.endsWith(".test.ts") && !name.endsWith(".unit.test.ts"));
const loopbackFetch = /\bexports\s*\.\s*default\s*\.\s*fetch\b/;

test.each(workerTests)("%s keeps Worker loopback out of shared request helpers", (name) => {
  const source = readFileSync(new URL(name, directory), "utf8");
  // Shared helpers are top-level declarations. Tests can still call the entrypoint explicitly.
  const loopbackHelpers = source.split(/^(?=\S)/m).flatMap((declaration) => {
    const helper = /^(?:const|(?:async )?function) (\w+)/.exec(declaration)?.[1];
    return helper && loopbackFetch.test(declaration) ? [helper] : [];
  });
  expect(loopbackHelpers).toEqual([]);
});

test("team.test.ts keeps Worker loopback out of wrapping-key cases", () => {
  const source = readFileSync(new URL("team.test.ts", directory), "utf8");
  const loopbackTests = source.split(/^(?=\S)/m).flatMap((declaration) => {
    const name = /^test\("([^"]+)"/.exec(declaration)?.[1];
    return name && declaration.includes("wrapRequest(") && loopbackFetch.test(declaration) ? [name] : [];
  });
  expect(loopbackTests).toEqual([]);
});
