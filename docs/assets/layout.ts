/**
 * Layouts over the diagram kit (./kit/diagram.ts, a copy that is not edited):
 * a flow on a grid, and calls between lanes. A source names its nodes and edges;
 * the sizes and the routes are worked out here.
 */

import { box, type Hue, INK, line, svg, text, zone } from "./kit/diagram.ts";

const NAME = 7.8;
const NOTE = 6.2;
const LABEL = 7.3;

const round = (value: number): number => Math.round(value * 10) / 10;

/** A node: its column and row, its name, its notes, one line each, and its hue. */
export type Node = [column: number, row: number, name: string, notes?: string | string[], hue?: Hue];

export interface EdgeOptions {
  dash?: boolean;
  /** Where a stepped edge turns: at its source (fan out) or at its target (fan in). */
  bend?: "source" | "target";
  /** Goes around the row, over or under it: for a way back, or past a node. */
  via?: "top" | "bottom";
}

/** An edge; from is "" for the way into the first state. */
export type Edge = [from: string, to: string, label?: string, options?: EdgeOptions];

export interface Flow {
  nodes: Record<string, Node>;
  edges: Edge[];
  /** Boundaries: a label and the nodes inside. */
  zones?: Array<[label: string, ...ids: string[]]>;
  /** Lines of text under the picture. */
  foot?: string[];
  /** Space between rows. */
  rowGap?: number;
}

interface Place {
  x: number;
  y: number;
  w: number;
  h: number;
  column: number;
  row: number;
}

const notesOf = (node: Node): string[] => (node[3] === undefined ? [] : [node[3]].flat());
const heightOf = (node: Node): number => 40 + Math.max(1, notesOf(node).length) * 16;
const widthOf = (node: Node): number =>
  Math.ceil(50 + Math.max(node[2].length * NAME, ...notesOf(node).map((note) => note.length * NOTE)));

function path(d: string, dash = false): string {
  return '<path class="ln' + (dash ? " dash" : "") + '" d="' + d + '" marker-end="url(#a)"/>';
}

/** A node of the kit; with more than one note, the same box grown downwards. */
function card(place: Place, node: Node): string {
  const { x, y, w, h } = place;
  const notes = notesOf(node);
  const hue = node[4] ?? INK;
  if (notes.length < 2) return box(x, y, w, hue, node[2], notes[0] ?? "", h);
  const ink = hue === INK;
  const stroke = ink ? "" : ' stroke="' + hue + '"';
  const fill = ink ? 'class="inkf"' : 'fill="' + hue + '"';
  return (
    '<rect class="node' + (ink ? " ink" : "") + '" x="' + x + '" y="' + y + '" width="' + w + '" height="' + h + '"' + stroke + "/>" +
    "<rect " + fill + ' x="' + (x + 18) + '" y="' + (y + 16) + '" width="10" height="10"/>' +
    text(x + 40, y + 25, node[2], "name", "start") +
    notes.map((note, i) => text(x + 40, y + 44 + i * 16, note, "note", "start")).join("")
  );
}

/** Draws nodes on a grid with edges between them, left to right. */
export function flow(label: string, spec: Flow): string {
  const ids = Object.keys(spec.nodes);
  const columns = 1 + Math.max(...ids.map((id) => spec.nodes[id][0]));
  const rows = 1 + Math.ceil(Math.max(...ids.map((id) => spec.nodes[id][1])));
  const zoned = spec.zones !== undefined;
  const rowGap = spec.rowGap ?? 24;

  const widths = Array.from({ length: columns }, (_, c) =>
    Math.max(0, ...ids.filter((id) => spec.nodes[id][0] === c).map((id) => widthOf(spec.nodes[id]))),
  );
  const heights = Array.from({ length: rows }, (_, r) =>
    Math.max(56, ...ids.filter((id) => spec.nodes[id][1] === r).map((id) => heightOf(spec.nodes[id]))),
  );
  const gaps = Array.from({ length: columns }, () => (zoned ? 72 : 44));
  let left = 20 + (zoned ? 16 : 0);
  for (const [from, to, words = "", options = {}] of spec.edges) {
    const need = words.length * LABEL + 28;
    if (from === "") {
      left = Math.max(left, 20 + need);
      continue;
    }
    if (!words || options.via) continue;
    const [a, b] = [spec.nodes[from], spec.nodes[to]];
    const [low, high] = [Math.min(a[0], b[0]), Math.max(a[0], b[0])];
    if (low === high) continue;
    const bent = a[1] !== b[1] ? 18 : 0;
    const between = widths.slice(low + 1, high).reduce((sum, w) => sum + w, 0);
    const own = gaps.slice(low, high - 1).reduce((sum, g) => sum + g, 0);
    gaps[high - 1] = Math.max(gaps[high - 1], need + bent - between - own);
  }

  const over = spec.edges.filter((edge) => edge[3]?.via === "top").length;
  const under = spec.edges.filter((edge) => edge[3]?.via === "bottom").length;
  const top = 20 + (zoned ? 36 : 0) + over * 34;
  const xs: number[] = [];
  let x = left;
  widths.forEach((w, c) => {
    xs.push(x);
    x += w + gaps[c];
  });
  const right = xs[columns - 1] + widths[columns - 1];
  const ys: number[] = [];
  let y = top;
  heights.forEach((h) => {
    ys.push(y);
    y += h + rowGap;
  });
  const bottom = y - rowGap;

  const place = (id: string): Place => {
    const node = spec.nodes[id];
    const [column, row] = node;
    const h = heightOf(node);
    const middle = (r: number): number => ys[r] + heights[r] / 2;
    const centre = (middle(Math.floor(row)) + middle(Math.ceil(row))) / 2;
    return { x: xs[column], y: round(centre - h / 2), w: widths[column], h, column, row };
  };
  const at = Object.fromEntries(ids.map((id) => [id, place(id)]));

  let lanes = { top: 0, bottom: 0 };
  const edges = spec.edges.map(([from, to, words = "", options = {}]) => {
    const b = at[to];
    const by = round(b.y + b.h / 2);
    if (from === "") return line(20, by, b.x - 2, by, words);
    const a = at[from];
    const ay = round(a.y + a.h / 2);
    if (options.via) {
      const up = options.via === "top";
      const n = lanes[options.via]++;
      const out = up ? top - 24 - n * 34 : bottom + 24 + n * 34;
      const back = b.column < a.column;
      const ax = round(a.x + a.w * (back ? 0.35 : 0.65));
      const bx = round(b.x + b.w * (back ? 0.65 : 0.35));
      const [from_, to_] = up ? [a.y, b.y - 2] : [a.y + a.h, b.y + b.h + 2];
      return (
        path("M" + ax + " " + from_ + "L" + ax + " " + out + "L" + bx + " " + out + "L" + bx + " " + to_, options.dash) +
        (words ? text((ax + bx) / 2, up ? out - 7 : out + 16, words, "label") : "")
      );
    }
    if (a.column === b.column) {
      const cx = a.x + 23;
      const down = b.y > a.y;
      const [y1, y2] = down ? [a.y + a.h, b.y - 2] : [a.y, b.y + b.h + 2];
      return line(cx, y1, cx, y2, "", options) + (words ? text(cx + 10, (y1 + y2) / 2 + 4, words, "label", "start") : "");
    }
    if (b.column < a.column) return line(a.x, ay, b.x + b.w + 2, by, words, options);
    const [x1, x2] = [a.x + a.w, b.x - 2];
    if (ay === by) return line(x1, ay, x2, by, words, options);
    if (!words && !options.bend) return line(x1, ay, x2, by, "", options);
    if (options.bend === "target") {
      const turn = x2 - 20;
      return (
        path("M" + x1 + " " + ay + "L" + turn + " " + ay + "L" + turn + " " + by + "L" + x2 + " " + by, options.dash) +
        (words ? text((x1 + turn) / 2, ay - 8, words, "label") : "")
      );
    }
    const turn = x1 + 18;
    return (
      path("M" + x1 + " " + ay + "L" + turn + " " + ay + "L" + turn + " " + by + "L" + x2 + " " + by, options.dash) +
      (words ? text((turn + x2) / 2, by - 8, words, "label") : "")
    );
  });

  const zones = (spec.zones ?? []).map(([name, ...inside]) => {
    const spots = inside.map((id) => at[id]);
    const [x1, y1] = [Math.min(...spots.map((s) => s.x)) - 16, Math.min(...spots.map((s) => s.y)) - 36];
    const [x2, y2] = [Math.max(...spots.map((s) => s.x + s.w)) + 16, Math.max(...spots.map((s) => s.y + s.h)) + 16];
    return zone(x1, y1, x2 - x1, y2 - y1, name);
  });

  const foot = spec.foot ?? [];
  const width = Math.max(right, 20 + Math.max(0, ...foot.map((words) => words.length * NOTE))) + 20 + (zoned ? 16 : 0);
  const footY = bottom + (zoned ? 16 : 0) + under * 34 + 30;
  const height = foot.length ? footY + (foot.length - 1) * 18 + 16 : bottom + (zoned ? 16 : 0) + under * 34 + 20;
  return svg(
    Math.ceil(width),
    Math.ceil(height),
    label,
    zones.join("") +
      edges.join("") +
      ids.map((id) => card(at[id], spec.nodes[id])).join("") +
      foot.map((words, i) => text(20, footY + i * 18, words, "note", "start")).join(""),
  );
}

/** One row of lanes: a call from a lane to another, or a line of text inside one. */
export type Call = [from: number, to: number, label: string, options?: { dash?: boolean }] | [lane: number, note: string];

/** Draws calls between parties, top to bottom. */
export function lanes(label: string, parties: string[], calls: Call[]): string {
  const [laneWidth, gap] = [190, 212];
  const left = (lane: number): number => 20 + lane * (laneWidth + gap);
  let y = 60;
  const drawn = calls.map((call, i) => {
    const before = calls[i - 1];
    if (typeof call[1] === "string") {
      y += before && typeof before[1] !== "string" ? 28 : 18;
      return text(left(call[0]) + laneWidth / 2, y, call[1]);
    }
    y += i === 0 ? 24 : 42;
    const [from, to, words, options] = call as [number, number, string, { dash?: boolean }?];
    const forward = to > from;
    return line(left(from) + (forward ? laneWidth : 0), y, left(to) + (forward ? -2 : laneWidth + 2), y, words, options);
  });
  const height = y + 30;
  return svg(
    left(parties.length - 1) + laneWidth + 20,
    height + 20,
    label,
    parties.map((name, i) => zone(left(i), 20, laneWidth, height - 20, name)).join("") + drawn.join(""),
  );
}
