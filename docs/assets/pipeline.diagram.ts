// The factory: two sources into one model, one model out to four targets and one database.

import { boxWidth, DATA, INK, line, SOURCE, svg, zone, box } from "./kit/diagram.ts";

/** A vertical S-curve from the bottom of one shape to the top of another: the arrowhead points down. */
const drop = (x1: number, y1: number, x2: number, y2: number): string => {
  const mid = (y1 + y2) / 2;
  const d = x1 === x2 ? "M" + x1 + " " + y1 + "L" + x2 + " " + y2 : "M" + x1 + " " + y1 + "C" + x1 + " " + mid + " " + x2 + " " + mid + " " + x2 + " " + y2;
  return '<path class="ln" d="' + d + '" marker-end="url(#a)"/>';
};

const p: [string, string] = [".proto + AIP annotations", "+ entity.v1 / store.v1 options"];
const q: [string, string] = ["GraphQL endpoint", "or .graphql SDL"];
const ps: [string, string] = ["proto source", "(protokit IR)"];
const qs: [string, string] = ["graphql source", "(introspect / SDL → IR)"];
const m: [string, string] = ["one model", "+ typed facets"];
const t: [string, string] = ["target × language", ""];
const langs: Array<[string, string]> = [
  ["Go", "gorm · repository · graphql"],
  ["Rust", "repository · influxdb"],
  ["TypeScript", "prisma"],
  ["SQL", "DDL + migrate.sql"],
];
const db: [string, string] = ["one database", ""];

const gap = 24;
const langWidths = langs.map((pair) => boxWidth(...pair));
const langsTotal = langWidths.reduce((sum, w) => sum + w, 0) + gap * (langs.length - 1);
const [wP, wQ, wPs, wQs, wM, wT, wDb] = [p, q, ps, qs, m, t, db].map((pair) => boxWidth(...pair));
const width = Math.max(langsTotal, wP + wQ + gap + 32) + 80;
const cx = width / 2;
const [y0, y1, y2, y3, y4, y5] = [56, 184, 296, 408, 520, 632];

const pairWidth = wP + gap + wQ;
const xP = cx - pairWidth / 2;
const xQ = xP + wP + gap;
const [cP, cQ] = [xP + wP / 2, xQ + wQ / 2];
let langX = cx - langsTotal / 2;
const spots = langWidths.map((w, i) => {
  const x = langX;
  langX += w + gap;
  return { x, w, centre: x + w / 2, spread: cx + (i - 1.5) * 36 };
});

export default svg(
  width,
  y5 + 56 + 24,
  "A .proto or a GraphQL schema becomes one model, which is rendered as Go, Rust, TypeScript or SQL for one database.",
  zone(20, y0 - 36, width - 40, 108, "Sources") +
    line(cP, y0 + 56, cP, y1 - 2) +
    line(cQ, y0 + 56, cQ, y1 - 2) +
    drop(cP, y1 + 56, cx - 36, y2 - 2) +
    drop(cQ, y1 + 56, cx + 36, y2 - 2) +
    line(cx, y2 + 56, cx, y3 - 2) +
    spots.map((s) => drop(s.spread, y3 + 56, s.centre, y4 - 2)).join("") +
    spots.map((s) => drop(s.centre, y4 + 56, s.spread, y5 - 2)).join("") +
    box(xP, y0, wP, SOURCE, ...p) +
    box(xQ, y0, wQ, SOURCE, ...q) +
    box(cP - wPs / 2, y1, wPs, INK, ...ps) +
    box(cQ - wQs / 2, y1, wQs, INK, ...qs) +
    box(cx - wM / 2, y2, wM, INK, ...m) +
    box(cx - wT / 2, y3, wT, INK, t[0]) +
    langs.map(([name, note], i) => box(spots[i].x, y4, spots[i].w, INK, name, note)).join("") +
    box(cx - wDb / 2, y5, wDb, DATA, db[0]),
);
