package outbound

import "github.com/whippet/corgi/internal/platform/redis"

// keyspace names the runtime state and channels of outbound Agents.
type keyspace struct{ redis.Keys }

func (k keyspace) session(ws, proj, agent string) string {
	return k.Of("session:agent:" + ws + ":" + proj + ":" + agent)
}

func (k keyspace) runtime(ws, proj, agent string) string {
	return k.Of("runtime:agent:" + ws + ":" + proj + ":" + agent)
}

func (k keyspace) queue(ws, proj, session string) string {
	return k.Of("outbound:queue:" + ws + ":" + proj + ":" + session)
}

func (k keyspace) wake(ws, proj, agent string) string {
	return k.Of("outbound:wake:" + ws + ":" + proj + ":" + agent)
}

func (k keyspace) commands(instance string) string { return k.Of("outbound:cmd:" + instance) }
func (k keyspace) ack(attempt string) string       { return k.Of("outbound:ack:" + attempt) }
func (k keyspace) attempt(attempt string) string   { return k.Of("outbound:attempt:" + attempt) }
func (k keyspace) artifacts(attempt string) string { return k.Of("outbound:artifacts:" + attempt) }
func (k keyspace) taskEvents(taskID string) string { return TaskEventsChannel(k.Keys, taskID) }

// TaskEventsChannel carries the live events of one task.
func TaskEventsChannel(k redis.Keys, taskID string) string { return k.Of("task:events:" + taskID) }
