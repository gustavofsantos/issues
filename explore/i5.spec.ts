// What must be true of the interface whatever keys are pressed, while an agent
// files issues and asks about them. Bombadil presses the keys: see
// https://github.com/antithesishq/bombadil. What each key does is for
// features/interface.feature to say.
import { always, eventually, next } from "@antithesishq/bombadil";
import { CharSet } from "@antithesishq/bombadil/actions";
import { extract, weighted } from "@antithesishq/bombadil/terminal";
import { CharSets, pasteText, typeFromSet } from "@antithesishq/bombadil/terminal/defaults/actions";

export { exitSuccess, noReplacementChars } from "@antithesishq/bombadil/terminal/defaults";

type Screen = {
  mode: "looking" | "carrying" | "adding" | "noting" | "editor" | "small" | "ended";
  // The section of each issue, by number, if all of them are in sight.
  places: Record<string, string> | null;
  carried: { id: string; from: string } | null;
  counted: boolean; // each heading has the number of issues under it
  message: string;
  framed: boolean; // the header, the keys and nothing past the margins
};

const sections = /^ {4}(Waiting for you|Doing|To do|Done)( \d+)?\s*$/;

const screen = extract((state): Screen => {
  const lines: string[] = [];
  for (let n = 0; n < state.grid.size.rows; n++) lines.push(state.grid.rowText(n).trimEnd());
  const out: Screen = { mode: "looking", places: null, carried: null, counted: true, message: "", framed: true };
  if (state.exitStatus) return { ...out, mode: "ended" };
  // The editor leaves the screen empty, except for the echo of a key.
  if (lines.filter((line) => line !== "").length < 2) return { ...out, mode: "editor" };
  // The narrow screens leave out some keys, and the wide ones have a margin.
  if (state.grid.size.columns !== 80 || lines.length < 8) return { ...out, mode: "small" };
  const keys = lines[lines.length - 1];
  out.message = lines[lines.length - 2].trim();
  out.framed = lines[0].startsWith("    Project:") && lines[1].startsWith("    Issues:") &&
    / esc (quit|close|cancel|put it back)$/.test(keys) && lines.every((line) => line === "" || line.startsWith("    "));
  if (keys.includes("leave it here")) out.mode = "carrying";
  else if (keys.includes("enter add")) out.mode = "adding";
  else if (/enter (note|answer)/.test(keys)) out.mode = "noting";
  if (out.mode === "adding") return out; // what is typed can look like anything

  const places: Record<string, string> = {};
  const headings: Record<string, number> = {};
  let section = "";
  for (const line of lines.slice(3, -2)) {
    const heading = line.match(sections);
    if (heading) {
      section = heading[1];
      if (heading[2]) headings[section] = Number(heading[2]);
      continue;
    }
    const row = line.match(/^ {4}[^│].* (\d+)$/);
    if (!row || line.length !== 76) continue;
    places[row[1]] = section;
    const from = line.match(/ from (Waiting for you|Doing|To do) +\d+$/);
    if (from && out.mode === "carrying") out.carried = { id: row[1], from: from[1] };
  }
  const open = lines[1].match(/(\d+) open$/);
  const headed = !Object.values(places).includes("");
  if (open && Number(open[1]) === Object.keys(places).length && headed) {
    out.places = places;
    for (const [name, count] of Object.entries(headings)) {
      if (Object.values(places).filter((place) => place === name).length !== count) out.counted = false;
    }
  }
  return out;
});

const pressed = extract((state) => (state.lastAction && "TypeText" in state.lastAction ? state.lastAction.TypeText : ""));

// A state can be caught in the middle of a change, above all of the size of the
// terminal. What is wrong must not stay.
const soon = (holds: () => boolean) => always(eventually(holds).within(1, "seconds"));

export const screenIsWhole = soon(() => screen.current.framed);

export const headingsCountTheirIssues = soon(() => screen.current.counted);

// The line over the keys says why, and undoing takes back what was added. A key
// pressed before the change was saved hides that line as soon as it appears.
export const noIssueLeavesWithoutAWord = always(() => {
  const before = screen.current;
  return next(() => {
    const after = screen.current;
    if (!before.places || !after.places) return true;
    if (before.mode === "looking" && after.mode !== "looking") return true;
    const left = Object.keys(before.places).filter((id) => !(id in after.places!));
    return left.every((id) =>
      new RegExp(`^${id} (is done|was deleted) `).test(after.message) || before.message.startsWith(`${id} was added `));
  });
});

export const escPutsTheIssueBack = always(() => {
  const before = screen.current;
  return next(() => {
    const after = screen.current;
    if (!before.carried || pressed.current !== "\x1b" || !after.places) return true;
    // The terminal waits for what may follow an esc, so it can take a moment.
    if (after.mode !== "looking") return true;
    // With enter just before it, the issue was still being saved in its new place.
    const saved = after.message.startsWith(`${before.carried.id} is `);
    return saved || after.places[before.carried.id] === before.carried.from;
  });
});

const press = (...keys: string[]) => typeFromSet(CharSet.fromLiterals(...keys));
const up = "\x1b[A";
const down = "\x1b[B";
const esc = "\x1b";
const undo = "\x1a";

const look = press(up, down, down, "\r", "a", "n", "m", "m", "e", "d", undo, undo)
  .when(() => screen.current.mode === "looking");
const carry = press(up, down, "\r", esc).when(() => screen.current.mode === "carrying");
const write = weighted([
  [4, typeFromSet(CharSets.UNICODE_SAFE)],
  [1, typeFromSet(CharSets.CONTROL_EDITING)],
  [1, pasteText("Pasted\nin two lines, and long enough to go past the end of the row where it is being written 12")],
  [3, press("\r", esc)],
]).when(() => screen.current.mode === "adding" || screen.current.mode === "noting");
const resize = weighted([
  [1, { Resize: { columns: [1, 200], rows: [1, 50] } }],
  [4, { Resize: { columns: 80, rows: [8, 50] } }],
]);

export const person = weighted([
  [60, look],
  [60, carry],
  [60, write],
  [1, press(esc)], // it can quit, which ends the run
  [3, resize],
  [20, resize.when(() => screen.current.mode === "small")],
]);
