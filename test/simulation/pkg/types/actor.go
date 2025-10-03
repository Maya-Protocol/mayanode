package types

import (
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

////////////////////////////////////////////////////////////////////////////////////////
// Actor
////////////////////////////////////////////////////////////////////////////////////////

// Actor is a node in the actor tree, which is processed as a DAG. Each actor has a set
// of operations to execute and a set of children. The actor will execute each operation
// in order until the operation returns Continue = false. If the operation returns
// Finish = true, the actor will stop executing and return the error. Once an actor has
// finished, the children of the actor will be executed. Actors may be appended to other
// actors, which results in the final descendants of the actor being parents of the
// appended actor - blocking the execution of the appended actor until all parents have
// completed, allowing for "fan in" of the execution DAG.
type Actor struct {
	// Name is the name of the actor.
	Name string

	// Timeout is the maximum amount of time the actor is allowed to execute.
	Timeout time.Duration

	// Interval is the amount of time to wait between operations.
	Interval time.Duration

	// Ops is the set of operations to execute.
	Ops []Op `json:"-"`

	// Children is the set of children to execute after the operations have completed.
	Children []*Actor

	// -------------------- internal --------------------

	log      zerolog.Logger
	parents  []*Actor
	started  *atomic.Bool
	finished *atomic.Bool
}

// Start will mark the actor as started.
func (a *Actor) Start() {
	a.started.Store(true)
}

// Started returns true if the actor has started executing.
func (a *Actor) Started() bool {
	return a.started.Load()
}

// Finished returns true if the actor has finished executing.
func (a *Actor) Finished() bool {
	return a.finished.Load()
}

// Parents returns the parents of the actor.
func (a *Actor) Parents() []*Actor {
	return a.parents
}

// WalkDepthFirst will walk the actor tree depth first and execute the provided function
// on each actor. If the function returns false, the walk will stop.
func (a *Actor) WalkDepthFirst(f func(*Actor) bool) (cont bool) {
	// Use a visited set so DAG nodes shared by multiple parents
	// are only visited once, avoiding exponential blow-up.
	visited := map[*Actor]bool{}
	var walk func(*Actor) bool
	walk = func(n *Actor) bool {
		if visited[n] {
			return true
		}
		visited[n] = true
		if !f(n) {
			return false
		}
		for _, child := range n.Children {
			if !walk(child) {
				return false
			}
		}
		return true
	}
	return walk(a)
}

// WalkBreadthFirst will walk the actor tree breadth first and execute the provided
// function on each actor. If the function returns false, the walk will stop.
func (a *Actor) WalkBreadthFirst(f func(*Actor) bool) (cont bool) {
	visited := map[*Actor]bool{}
	queue := []*Actor{a}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if visited[n] {
			continue
		}
		visited[n] = true
		if !f(n) {
			return false
		}
		for _, child := range n.Children {
			if !visited[child] {
				queue = append(queue, child)
			}
		}
	}
	return true
}

// InitRoot will initialize the entire actor tree.
func (a *Actor) InitRoot() {
	a.WalkDepthFirst(func(b *Actor) bool {
		b.started = &atomic.Bool{}
		b.finished = &atomic.Bool{}
		b.log = log.Logger.With().Str("actor", b.Name).Logger()
		if b.Timeout == 0 {
			b.Timeout = time.Minute
		}
		if b.Interval == 0 {
			b.Interval = time.Second
		}
		for _, child := range b.Children {
			child.parents = append(child.parents, b)
		}
		return true
	})

	// mark root as started and finished
	a.started.Store(true)
	a.finished.Store(true)
}

// Append will append the provided actor - all descendants of the actor will be parents
// of the provided actor (the provided actor and descendants will not be executed until
// all parents have completed).
func (a *Actor) Append(b *Actor) {
	// If b is already reachable from a, avoid re-appending to prevent
	// duplicate edges or self-cycles when called repeatedly.
	already := false
	a.WalkDepthFirst(func(n *Actor) bool {
		if n == b {
			already = true
			return false
		}
		return true
	})
	if already {
		return
	}

	// Gather all unique final descendants (leaves) of a.
	leavesSet := map[*Actor]bool{}
	a.WalkDepthFirst(func(actor *Actor) bool {
		if len(actor.Children) == 0 {
			leavesSet[actor] = true
		}
		return true
	})

	// Convert set to slice
	var leaves []*Actor
	for leaf := range leavesSet {
		leaves = append(leaves, leaf)
	}

	// Append b as a child to each unique leaf, avoiding duplicate edges.
	for _, leaf := range leaves {
		exists := false
		for _, child := range leaf.Children {
			if child == b {
				exists = true
				break
			}
		}
		if !exists {
			leaf.Children = append(leaf.Children, b)
		}
	}

	// Update b.parents to the union of existing parents and new leaves.
	parentSet := map[*Actor]bool{}
	for _, p := range b.parents {
		parentSet[p] = true
	}
	for _, leaf := range leaves {
		parentSet[leaf] = true
	}
	b.parents = b.parents[:0]
	for p := range parentSet {
		b.parents = append(b.parents, p)
	}
}

// SetLogger will set the logger for the actor.
func (a *Actor) SetLogger(l zerolog.Logger) {
	a.log = l
}

// Log will return the logger for the actor.
func (a *Actor) Log() *zerolog.Logger {
	return &a.log
}

// Execute will execute the actor.
func (a *Actor) Execute(c *OpConfig) (err error) {
	start := time.Now()

	// mark finished on return
	defer func() {
		a.finished.Store(true)
	}()

	for _, op := range a.Ops {
		for { // run each op until continue or finished
			result := op(c)
			if result.Error != nil {
				a.Log().Err(result.Error).Msg("op failed")
			}
			if result.Finish {
				return result.Error
			}
			if result.Continue {
				break
			}
			if a.Timeout > 0 && time.Since(start) > a.Timeout {
				return ErrTimeout
			}
			time.Sleep(a.Interval)
		}
	}

	return nil
}
