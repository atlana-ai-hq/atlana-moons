package mission

// Fleet is the open work, each task and goal in one place: under what
// delegated it when the records name that and it is still there.
type Fleet struct {
	Goals  map[string][]GoalNode // by orchestrator, whether or not it is still there
	Yours  []TaskNode            // tasks the person delegated
	Others []TaskNode            // of a plan or a workflow, or whose parent isn't known or shown
}

// GoalNode is a goal with its open tasks and sub-goals.
type GoalNode struct {
	GoalView
	Tasks []TaskNode
	Goals []GoalNode
}

// TaskNode is an open task with the open tasks that fix it.
type TaskNode struct {
	Agent
	Fixes []TaskNode
}

// Fleet places every open task once. Goals that ended show only while a task
// or sub-goal of theirs is open. Records that point at each other in a circle
// are listed too, never followed for ever.
func (s State) Fleet() Fleet {
	f := Fleet{Goals: map[string][]GoalNode{}}
	goals, active := map[string]bool{}, map[string]bool{}
	for _, g := range s.Goals.Items {
		goals[g.ID] = true
	}
	for _, a := range s.Active {
		active[a.ID] = true
	}
	ofGoal, fixes := map[string][]Agent{}, map[string][]Agent{}
	var yours, others []Agent
	for _, a := range s.Active {
		switch {
		case goals[a.Goal]:
			ofGoal[a.Goal] = append(ofGoal[a.Goal], a)
		case a.Facts.ParentKind == "fix" && active[a.Facts.Parent]:
			fixes[a.Facts.Parent] = append(fixes[a.Facts.Parent], a)
		case a.Facts.ParentKind == "user":
			yours = append(yours, a)
		default:
			others = append(others, a)
		}
	}

	placed := map[string]bool{}
	var tasks func(list []Agent) []TaskNode
	tasks = func(list []Agent) []TaskNode {
		var out []TaskNode
		for _, a := range list {
			if !placed[a.ID] {
				placed[a.ID] = true
				out = append(out, TaskNode{Agent: a, Fixes: tasks(fixes[a.ID])})
			}
		}
		return out
	}

	subs := map[string][]GoalView{}
	for _, g := range s.Goals.Items {
		if g.Parent != "" {
			subs[g.Parent] = append(subs[g.Parent], g)
		}
	}
	var live func(g GoalView, seen map[string]bool) bool
	live = func(g GoalView, seen map[string]bool) bool {
		if seen[g.ID] {
			return false
		}
		seen[g.ID] = true
		if g.Open() || len(ofGoal[g.ID]) > 0 {
			return true
		}
		for _, c := range subs[g.ID] {
			if live(c, seen) {
				return true
			}
		}
		return false
	}
	shown := map[string]bool{}
	var node func(g GoalView) GoalNode
	node = func(g GoalView) GoalNode {
		shown[g.ID] = true
		n := GoalNode{GoalView: g, Tasks: tasks(ofGoal[g.ID])}
		for _, c := range subs[g.ID] {
			if !shown[c.ID] && live(c, map[string]bool{}) {
				n.Goals = append(n.Goals, node(c))
			}
		}
		return n
	}
	for _, circles := range []bool{false, true} { // what is left after the first pass has no top
		for _, g := range s.Goals.Items {
			if !shown[g.ID] && (circles || !goals[g.Parent]) && live(g, map[string]bool{}) {
				f.Goals[g.Orchestrator] = append(f.Goals[g.Orchestrator], node(g))
			}
		}
	}
	f.Yours = tasks(yours)
	f.Others = tasks(others)
	f.Others = append(f.Others, tasks(s.Active)...) // fixes of each other
	return f
}
