package i18n

// US-32: shared moons carry a role.
func init() {
	add(map[string]string{
		"NAME\tKIND\tROLE\tDESCRIPTION\tTAGS\tCATALOGUE":                           "NOME\tTIPO\tPAPEL\tDESCRIÇÃO\tTAGS\tCATÁLOGO",
		"set this role in the installed moon: worker, orchestrator or watcher":     "define este papel no moon instalado: worker, orchestrator ou watcher",
		"--role is for moons; a pack takes the role of the moon it is added to":    "--role é para moons; um pack usa o papel do moon em que é instalado",
		"%s sets no role, so nothing limits what it can do; add --role to set one": "%s não define papel, então nada limita o que ele pode fazer; use --role para definir um",
		"%s, role %s": "%s, papel %s",
		"%s: role %s": "%s: papel %s",
		"can't set the role in %s: change its role line by hand": "não foi possível definir o papel em %s: mude a linha role à mão",
	})
}
