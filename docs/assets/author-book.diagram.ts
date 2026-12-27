// The ER diagram every database target writes: an author writes books.

import { flow } from "./layout.ts";

export default flow("An author writes any number of books; a book belongs to one author through author_id.", {
  nodes: {
    author: [0, 0, "AUTHOR", ["string id PK", "string name UK", "string display_name", "string bio", "timestamptz created_at", "timestamptz updated_at"]],
    book: [1, 0, "BOOK", ["string id PK", "string author_id FK", "string title"]],
  },
  edges: [["author", "book", "writes"]],
  foot: ["AUTHOR ||--o{ BOOK: one author, zero or more books."],
});
