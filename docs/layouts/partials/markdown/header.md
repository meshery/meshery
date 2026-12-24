{{- /*
  Opening of a Markdown (`md` output format) page rendered from data rather
  than from the page's own text: the title, the description and the llms.txt
  pointer, framed as Docsy's layouts/all.md frames every other page. The
  caller's content follows after a separator. Model pages carry their
  one-line summary in `subtitle` rather than `description`. No trailing
  newline: the caller starts its content with a blank line.
*/ -}}
# {{ .Title | strings.TrimSpace }}
{{ with .Description | default .Params.subtitle | strings.TrimSpace }}
> {{ replace . "\n" "\n> " }}
{{ end }}
---

LLMS index: [llms.txt]({{ "llms.txt" | relURL }})

---
{{- /**/ -}}
