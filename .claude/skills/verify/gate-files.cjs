#!/usr/bin/env node
// Usage: node gate-files.cjs <operation> <file> [argument] [key]
// The file operations of gate.sh, which plays the part of a damaged file, of time that passes, and of a log reader.
//   flip <file> <key>    changes one character of the signature of the compact JWS at <key>
//   age <file> <hours> [key]   moves the timestamp (default confirmed_at) of the stored policy <hours> into the past
//   log <file>           checks that each audit record links to the record before it, and prints the actions
//   deny <file> <regex>  prints true when the file is one JSON document that denies a PreToolUse call for a matching reason
const fs = require("fs");
const [operation, file, argument, key = "confirmed_at"] = process.argv.slice(2);
const text = fs.readFileSync(file, "utf8");

if (operation === "log") {
  const records = text.trimEnd().split("\n").map((line) => JSON.parse(line));
  const isHash = (value) => typeof value === "string" && /^[0-9a-f]{64}$/.test(value);
  let previous = "0".repeat(64);
  records.forEach((record, index) => {
    if (!isHash(record.hash) || !isHash(record.prev_hash)) {
      throw new Error(`record ${index + 1} needs two lowercase 64-digit hex hashes`);
    }
    if (record.prev_hash !== previous || record.id !== String(index + 1)) {
      throw new Error(`record ${record.id} does not link to the record before it`);
    }
    previous = record.hash;
  });
  console.log(records.map((record) => record.action).join(" "));
} else if (operation === "deny") {
  let denied = false;
  try {
    const output = JSON.parse(text).hookSpecificOutput;
    denied = output.hookEventName === "PreToolUse" && output.permissionDecision === "deny" &&
      typeof output.permissionDecisionReason === "string" && new RegExp(argument).test(output.permissionDecisionReason);
  } catch (error) {
    denied = false;
  }
  console.log(denied);
} else {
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
