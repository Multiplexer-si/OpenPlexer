#!/usr/bin/env node
// Usage: node gate-files.cjs <operation> <file> [argument] [key]
// The file operations of gate.sh, which plays the part of a damaged file, of time that passes, and of a log reader.
//   flip <file> <key>    changes one character of the signature of the compact JWS at <key>
//   age <file> <hours> [key]   moves the timestamp (default confirmed_at) of the stored policy <hours> into the past
//   log <file>           checks that each audit record links to the record before it, and prints the actions
//   deny <file> <regex>  prints true when the file is strict UTF-8 without a byte order mark and JSON.parse reads it
//                        as one document that denies a PreToolUse call for a matching reason; otherwise prints false
// An error names the operation and never quotes the file, because the file can hold a secret.
const fs = require("fs");
const [operation, file, argument, key = "confirmed_at"] = process.argv.slice(2);
// Malformed bytes throw. A byte order mark stays in the text, so JSON.parse rejects it.
const read = () => new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(fs.readFileSync(file));

function denies() {
  try {
    const output = JSON.parse(read()).hookSpecificOutput;
    return output.hookEventName === "PreToolUse" && output.permissionDecision === "deny" &&
      typeof output.permissionDecisionReason === "string" && new RegExp(argument).test(output.permissionDecisionReason);
  } catch (error) {
    return false;
  }
}

function main() {
  if (operation === "deny") {
    console.log(denies());
    return;
  }
  const text = read();
  if (operation === "log") {
    const records = text.trimEnd().split("\n").map((line) => JSON.parse(line));
    const isHash = (value) => typeof value === "string" && /^[0-9a-f]{64}$/.test(value);
    let previous = "0".repeat(64);
    records.forEach((record, index) => {
      if (!isHash(record.hash) || !isHash(record.prev_hash)) {
        throw new Error(`record ${index + 1} needs two lowercase 64-digit hex hashes`);
      }
      if (record.prev_hash !== previous || record.id !== String(index + 1)) {
        throw new Error(`record ${index + 1} does not link to the record before it`);
      }
      previous = record.hash;
    });
    console.log(records.map((record) => record.action).join(" "));
    return;
  }
  const doc = JSON.parse(text);
  if (operation === "flip") {
    const segments = doc[argument].split(".");
    segments[2] = (segments[2][0] === "A" ? "B" : "A") + segments[2].slice(1);
    doc[argument] = segments.join(".");
  } else if (operation === "age") {
    doc[key] = new Date(Date.now() - Number(argument) * 3600 * 1000).toISOString();
  } else {
    throw new Error(`unknown operation ${operation}`);
  }
  fs.writeFileSync(file, JSON.stringify(doc));
}

try {
  main();
} catch (error) {
  const shape = error instanceof SyntaxError || error instanceof TypeError;
  console.error(`gate-files ${operation}: ${shape ? "the file is not the expected JSON" : error.message}`);
  process.exit(1);
}
