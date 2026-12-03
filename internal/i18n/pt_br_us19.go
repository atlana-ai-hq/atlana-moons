package i18n

// US-19: security hardening (script approvals, serve socket folder, publish --into).
func init() {
	add(map[string]string{
		"couldn't clear the script approvals of %s: %v":                                       "não foi possível limpar as aprovações de scripts de %s: %v",
		"the socket folder %s is not a real folder":                                           "a pasta do socket %s não é uma pasta de verdade",
		"the socket folder %s belongs to another user":                                        "a pasta do socket %s pertence a outro usuário",
		"can't make the socket folder %s private: %v":                                         "não deu para tornar privada a pasta do socket %s: %v",
		"%s is in the way and is not a socket left by moons; remove it yourself":              "%s está no caminho e não é um socket deixado pelo moons; remova-o você mesmo",
		"with --into: copy files that look like secrets (.env, keys, credentials) too":        "com --into: copiar também arquivos que parecem segredos (.env, chaves, credenciais)",
		"%s holds files that look like secrets: %s; remove them or pass --allow-secret-files": "%s tem arquivos que parecem segredos: %s; remova-os ou passe --allow-secret-files",
	})
}
