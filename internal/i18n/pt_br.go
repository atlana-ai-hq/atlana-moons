package i18n

// ptBR maps each English message to its Brazilian Portuguese translation.
// Keep the format verbs (%s, %q, %d, %w…) in the same order. The catalog is
// split by package (pt_br_<package>.go); TestCatalogCoversCode checks that every
// message the code translates has an entry.
var ptBR = map[string]string{
	"invalid usage": "uso inválido",
}
