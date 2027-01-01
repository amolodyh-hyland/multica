-- Single statement: CREATE INDEX CONCURRENTLY cannot run inside a transaction
-- or share a multi-command migration file.
--
-- Serves the override branch of ListClaimCandidateAgents, which runs on every
-- claim poll. Without it, finding queued runs explicitly switched to a runtime
-- intersects the runtime and queued-status indexes and reads every queued run
-- in the deployment. Partial on queued override rows, so it stays tiny.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_agent_task_queue_runtime_override_queued
    ON agent_task_queue (runtime_override_id)
    WHERE status = 'queued' AND runtime_override_id IS NOT NULL;
