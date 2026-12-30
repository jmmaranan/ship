# ship v2 — Markdown Viewer Test!!

Press **`v`** to toggle between **Rendered** (`glamour/v2`) and **Source** (line-numbered + syntax highlighted), **`w`** to wrap long lines, and **`@`** to reference this file or selected source lines to the active pane.

## Checklist

- [x] GFM headings, bold/italic, inline `code`
- [x] GFM tables and fenced syntax blocks
- [ ] Press `e` to open in your default editor

## Sample Table

| Format                       | Viewer Mode                   | Fallback              |
| :--------------------------- | :---------------------------- | :-------------------- |
| `.md`                        | Glamour v2 Rendered / Source  | Raw UTF-8             |
| `.html`                      | Reader / Source / `b` Browser | Raw UTF-8             |
| `.png` `.jpg` `.gif` `.webp` | Kitty Graphics PNG            | 24-bit `▀` Half-Block |

## Fenced Go Block

```go
package main

import "fmt"

func main() {
	fmt.Println("ship v2 viewer ready")
}
```
