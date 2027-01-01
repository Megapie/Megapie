const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { test } = require("node:test");

const file = path.join(process.env.MAGPIE_ROUTING_ASSETS || path.join(__dirname, "../assets"), "routing/memberflow.js");
const context = vm.createContext({});
vm.runInContext(fs.readFileSync(file, "utf8") + "\nthis.memberTurns = memberTurns;", context);

const week = "2027-01-05T00:00:00Z";
const node = (mode, ...seats) => ({ mode, seats: seats.map((s) => (typeof s === "string" ? { id: s } : s)) });
// a turn as TestGroupConversationTurns writes it: who was asked, and in
// brackets the one left before it was asked
const told = (mode, ...nodes) => context.memberTurns(mode, nodes).map((x) =>
  (x.spent ? `(${x.spent.id}) ` : "") + x.seat.id).join(" | ");

test("The turns drawn are the gateway's", () => {
  // group_conversation_test.go holds the gateway to these
  assert.equal(told("order", node("", "x1", "x2"), node("", "y1")), "x1 | x1 | x1 | x1");
  assert.equal(told("order", node("rotate", "x1", "x2"), node("", "y1")), "x1 | x1 | x1 | x1");
  assert.equal(told("", node("", "x1", "x2"), node("", "y1")), "x1 | x1 | x1 | x1");
  assert.equal(told("", node("", { id: "x2", resets: week }, { id: "x1", resets: week }), node("", { id: "y1", resets: week })),
    "x2 | x2 | (x2) x1 | (x1) y1");
});

test("In turn goes round the providers, and round the accounts of one set so", () => {
  assert.equal(told("rotate", node("rotate", "x1", "x2"), node("rotate", "y1", "y2", "y3")), "x1 | y1 | x2 | y2 | x1 | y3");
  assert.equal(told("rotate", node("", "x1", "x2"), node("", "y1")), "x1 | y1 | x1 | y1");
});

test("One that can't answer now isn't sent a turn while another can", () => {
  const out = { id: "x1", state: "spent" }, resting = { id: "x2", state: "resting" };
  assert.equal(told("order", node("", "x3", out), node("", "y1")), "x3 | x3 | x3 | x3");
  assert.equal(told("order", node("", out, resting), node("", "y1")), "y1 | y1 | y1 | y1");
  assert.equal(told("order", node("", out)), "");
  assert.equal(told(""), "");
});

test("An ordinary turn has a single recipient even when other keys are available", () => {
 for(const strategy of ["order","","rotate"]) {
   const turns=context.memberTurns(strategy,[node("","x1","x2"),node("","y1")]);
   assert.equal(turns.length,4);
   for(const turn of turns) assert.deepEqual(Object.keys(turn).sort(),["node","seat"]);
 }
});
