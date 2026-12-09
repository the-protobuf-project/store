{{.Header}}
{{- with .Pkg}}{{template "package" .}}{{else}}

//! {{.Doc}}
{{- end}}
{{if .Mods}}
{{range .Mods}}{{$.Vis}} mod {{.}};
{{end}}{{end -}}
