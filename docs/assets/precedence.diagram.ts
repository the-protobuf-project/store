// Which source names the database or schema, most specific first.

import { flow } from "./layout.ts";

export default flow("A per-file annotation wins over a matched store.yaml rule, which wins over the package-path default.", {
  nodes: {
    annotation: [0, 0, "(entity.v1.datasource)", "per-file annotation"],
    rule: [1, 0, "store.yaml", "matched rule"],
    path: [2, 0, "package-path", "default"],
  },
  edges: [
    ["annotation", "rule", "wins over"],
    ["rule", "path", "wins over"],
  ],
});
