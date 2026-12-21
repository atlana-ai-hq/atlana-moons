package i18n

// Ecosystem US-2: Moons execution safety and durable task lifecycle.
func init() {
	add(map[string]string{
		"the branch %s moved since the task reported (%s, now %s); nothing was merged. /reject it so the task reports what it has now": "o branch %s mudou desde o relatório da tarefa (%s, agora %s); nada foi mesclado. Use /reject para que a tarefa relate o que tem agora",
	})
}
