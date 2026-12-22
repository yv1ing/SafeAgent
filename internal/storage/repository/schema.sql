-- SafeAgent schema baseline. This is the single source of DDL truth. There is no migration path: an
-- existing database with a different fingerprint is refused at startup and must be recreated. The
-- encryption key is supplied by configuration and is never stored here; signatures use the separate
-- Ed25519 key and their public half travels with every exported bundle.

CREATE TABLE IF NOT EXISTS users (
    id text PRIMARY KEY,
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    administrator boolean NOT NULL DEFAULT false,
    must_change_password boolean NOT NULL DEFAULT false,
    disabled boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sessions (
    id text PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_user ON sessions (user_id);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions (expires_at);

CREATE TABLE IF NOT EXISTS projects (
    id text PRIMARY KEY,
    name text NOT NULL,
    retention_days integer NOT NULL DEFAULT 30,
    auxiliary_retention_days integer NOT NULL DEFAULT 3,
    requests_per_minute integer NOT NULL DEFAULT 0,
    concurrency integer NOT NULL DEFAULT 0,
    daily_token_quota bigint NOT NULL DEFAULT 0,
    default_max_output_tokens integer NOT NULL DEFAULT 0,
    stream_review_bytes integer NOT NULL DEFAULT 8192,
    stream_review_timeout_ms integer NOT NULL DEFAULT 300,
    coverage_threshold double precision NOT NULL DEFAULT 0.9,
    default_route_id text NOT NULL DEFAULT '',
    rules_version bigint NOT NULL DEFAULT 0,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT projects_retention CHECK (retention_days BETWEEN 1 AND 3650),
    CONSTRAINT projects_auxiliary_retention CHECK (auxiliary_retention_days BETWEEN 0 AND 90),
    CONSTRAINT projects_stream_review CHECK (
        stream_review_bytes BETWEEN 0 AND 65536 AND stream_review_timeout_ms BETWEEN 0 AND 5000
    ),
    CONSTRAINT projects_coverage CHECK (coverage_threshold BETWEEN 0 AND 1)
);

CREATE TABLE IF NOT EXISTS project_members (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL DEFAULT 'viewer',
    PRIMARY KEY (project_id, user_id),
    CONSTRAINT project_members_role CHECK (role IN ('admin','approver','viewer'))
);
CREATE INDEX IF NOT EXISTS project_members_user ON project_members (user_id);

CREATE TABLE IF NOT EXISTS agent_keys (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    label text NOT NULL,
    hash text NOT NULL UNIQUE,
    prefix text NOT NULL,
    requests_per_minute integer NOT NULL DEFAULT 0,
    concurrency integer NOT NULL DEFAULT 0,
    trust_level integer NOT NULL DEFAULT 0,
    role text NOT NULL DEFAULT 'agent',
    enabled boolean NOT NULL DEFAULT true,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL,
    last_used_at timestamptz
);
CREATE INDEX IF NOT EXISTS agent_keys_project ON agent_keys (project_id, created_at DESC);

CREATE TABLE IF NOT EXISTS providers (
    id text PRIMARY KEY,
    source text NOT NULL,
    label text NOT NULL,
    endpoints jsonb NOT NULL DEFAULT '{}',
    seed_version integer NOT NULL DEFAULT 0,
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    deleted_at timestamptz,
    CONSTRAINT providers_source CHECK (source IN ('builtin','custom'))
);

CREATE TABLE IF NOT EXISTS channels (
    id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES providers(id) ON DELETE RESTRICT,
    name text NOT NULL,
    base_url text NOT NULL,
    headers_sealed text NOT NULL DEFAULT '',
    forward_headers jsonb NOT NULL DEFAULT '[]',
    default_max_output_tokens integer NOT NULL DEFAULT 0,
    timeout_seconds integer NOT NULL DEFAULT 0,
    first_byte_timeout_seconds integer NOT NULL DEFAULT 0,
    allow_private_network boolean NOT NULL DEFAULT false,
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    deleted_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS channels_provider_name ON channels (provider_id, name) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS channel_keys (
    id text PRIMARY KEY,
    channel_id text NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    label text NOT NULL DEFAULT '',
    suffix text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true
);
CREATE INDEX IF NOT EXISTS channel_keys_channel ON channel_keys (channel_id);

CREATE TABLE IF NOT EXISTS models (
    id text PRIMARY KEY,
    provider_id text NOT NULL REFERENCES providers(id) ON DELETE RESTRICT,
    upstream_name text NOT NULL,
    display_name text NOT NULL DEFAULT '',
    kind text NOT NULL,
    input_price bigint NOT NULL DEFAULT 0,
    output_price bigint NOT NULL DEFAULT 0,
    cache_read_price bigint NOT NULL DEFAULT 0,
    cache_write_price bigint NOT NULL DEFAULT 0,
    currency text NOT NULL DEFAULT 'USD',
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    deleted_at timestamptz,
    CONSTRAINT models_kind CHECK (kind IN ('generation','embedding','moderation'))
);
CREATE UNIQUE INDEX IF NOT EXISTS models_provider_upstream ON models (provider_id, upstream_name) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS channel_capability_overrides (
    channel_id text NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    model_id text NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    format text NOT NULL,
    field text NOT NULL,
    value jsonb NOT NULL DEFAULT '{}',
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (channel_id, model_id, format, field)
);

CREATE TABLE IF NOT EXISTS model_routes (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    deleted_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS model_routes_project_name ON model_routes (project_id, name) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS route_aliases (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    alias text NOT NULL,
    route_id text NOT NULL REFERENCES model_routes(id) ON DELETE CASCADE,
    source text NOT NULL DEFAULT 'manual',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (project_id, alias),
    CONSTRAINT route_aliases_source CHECK (source IN ('manual','renamed'))
);
CREATE INDEX IF NOT EXISTS route_aliases_route ON route_aliases (route_id);

CREATE TABLE IF NOT EXISTS route_targets (
    id text PRIMARY KEY,
    route_id text NOT NULL REFERENCES model_routes(id) ON DELETE CASCADE,
    channel_id text NOT NULL REFERENCES channels(id) ON DELETE RESTRICT,
    model_id text NOT NULL REFERENCES models(id) ON DELETE RESTRICT,
    format text NOT NULL DEFAULT '',
    priority integer NOT NULL DEFAULT 0,
    weight integer NOT NULL DEFAULT 1,
    max_output_tokens integer NOT NULL DEFAULT 0,
    enabled boolean NOT NULL DEFAULT true,
    disabled_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    UNIQUE (route_id, channel_id, model_id, format)
);
CREATE INDEX IF NOT EXISTS route_targets_route ON route_targets (route_id);
CREATE INDEX IF NOT EXISTS route_targets_channel ON route_targets (channel_id);
CREATE INDEX IF NOT EXISTS route_targets_model ON route_targets (model_id);

CREATE TABLE IF NOT EXISTS redaction_rules (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind text NOT NULL,
    detector text NOT NULL DEFAULT '',
    pattern text NOT NULL DEFAULT '',
    capture text NOT NULL DEFAULT '',
    label text NOT NULL,
    action text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1,
    CONSTRAINT redaction_rules_action CHECK (action IN ('replace','block','alert'))
);
CREATE INDEX IF NOT EXISTS redaction_rules_project ON redaction_rules (project_id);

CREATE TABLE IF NOT EXISTS policy_versions (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    version bigint NOT NULL,
    document jsonb NOT NULL,
    hash text NOT NULL,
    note text NOT NULL DEFAULT '',
    created_by text NOT NULL DEFAULT '',
    approval_id text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'active',
    created_at timestamptz NOT NULL,
    UNIQUE (project_id, version),
    CONSTRAINT policy_versions_state CHECK (state IN ('pending','active','rejected','superseded'))
);
CREATE INDEX IF NOT EXISTS policy_versions_project ON policy_versions (project_id, version DESC);
CREATE UNIQUE INDEX IF NOT EXISTS policy_versions_one_active ON policy_versions (project_id) WHERE state = 'active';

-- Task graph. tasks, turns and agent_instances are projections over agent_events and lineage
-- evidence. Only agent_events is the write model; the rest is rebuilt from it.
CREATE TABLE IF NOT EXISTS tasks (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    agent_key_id text NOT NULL,
    kind text NOT NULL DEFAULT 'main',
    state text NOT NULL DEFAULT 'open',
    unresolved boolean NOT NULL DEFAULT false,
    root_instance_id text NOT NULL DEFAULT '',
    goal text NOT NULL DEFAULT '',
    verdict text NOT NULL DEFAULT 'unknown',
    coverage double precision NOT NULL DEFAULT 1,
    coverage_threshold double precision NOT NULL DEFAULT 0.9,
    risk double precision NOT NULL DEFAULT 0,
    max_severity text NOT NULL DEFAULT '',
    first_event_at timestamptz NOT NULL,
    last_event_at timestamptz NOT NULL,
    ended_at timestamptz,
    created_at timestamptz NOT NULL,
    CONSTRAINT tasks_kind CHECK (kind IN ('main','auxiliary')),
    CONSTRAINT tasks_state CHECK (state IN ('open','ended')),
    CONSTRAINT tasks_verdict CHECK (verdict IN ('safe','unsafe','unknown'))
);
CREATE INDEX IF NOT EXISTS tasks_project ON tasks (project_id, last_event_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS tasks_project_state ON tasks (project_id, state, last_event_at DESC);
CREATE INDEX IF NOT EXISTS tasks_project_unresolved ON tasks (project_id, last_event_at DESC) WHERE unresolved;
CREATE INDEX IF NOT EXISTS tasks_idle ON tasks (last_event_at) WHERE state = 'open' AND kind = 'main';

CREATE TABLE IF NOT EXISTS turns (
    id text PRIMARY KEY,
    task_id text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    project_id text NOT NULL,
    instance_id text NOT NULL DEFAULT '',
    ordinal bigint NOT NULL DEFAULT 0,
    state text NOT NULL DEFAULT 'open',
    goal text NOT NULL DEFAULT '',
    duplicate_count bigint NOT NULL DEFAULT 0,
    started_at timestamptz NOT NULL,
    ended_at timestamptz,
    UNIQUE (task_id, ordinal)
);
CREATE INDEX IF NOT EXISTS turns_task ON turns (task_id, ordinal, started_at);
CREATE INDEX IF NOT EXISTS turns_project ON turns (project_id, started_at DESC);

CREATE TABLE IF NOT EXISTS agent_definitions (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    fingerprint text NOT NULL,
    client_family text NOT NULL,
    stable boolean NOT NULL DEFAULT true,
    first_seen_at timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    UNIQUE (project_id, fingerprint)
);
CREATE INDEX IF NOT EXISTS agent_definitions_project ON agent_definitions (project_id, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS agent_instances (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    task_id text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    turn_id text NOT NULL DEFAULT '',
    definition_id text NOT NULL DEFAULT '',
    parent_instance_id text NOT NULL DEFAULT '',
    delegation_call_id text NOT NULL DEFAULT '',
    kind text NOT NULL DEFAULT 'main',
    origin text NOT NULL DEFAULT 'none',
    state text NOT NULL DEFAULT 'open',
    coverage double precision NOT NULL DEFAULT 1,
    risk double precision NOT NULL DEFAULT 0,
    verdict text NOT NULL DEFAULT 'unknown',
    max_severity text NOT NULL DEFAULT '',
    chain_head text NOT NULL DEFAULT '',
    event_count bigint NOT NULL DEFAULT 0,
    expected_boundaries bigint NOT NULL DEFAULT 0,
    observed_boundaries bigint NOT NULL DEFAULT 0,
    capture_gaps bigint NOT NULL DEFAULT 0,
    first_event_at timestamptz NOT NULL,
    last_event_at timestamptz NOT NULL,
    ended_at timestamptz,
    created_at timestamptz NOT NULL,
    CONSTRAINT agent_instances_kind CHECK (kind IN ('main','subagent','auxiliary')),
    CONSTRAINT agent_instances_origin CHECK (origin IN ('exact','native','content','none')),
    CONSTRAINT agent_instances_state CHECK (state IN ('open','ended','interrupted')),
    CONSTRAINT agent_instances_verdict CHECK (verdict IN ('safe','unsafe','unknown'))
);
CREATE INDEX IF NOT EXISTS agent_instances_task ON agent_instances (task_id, first_event_at, id);
CREATE INDEX IF NOT EXISTS agent_instances_parent ON agent_instances (parent_instance_id) WHERE parent_instance_id <> '';
CREATE INDEX IF NOT EXISTS agent_instances_project ON agent_instances (project_id, last_event_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS agent_instances_definition ON agent_instances (definition_id, last_event_at DESC) WHERE definition_id <> '';

-- Authoritative event chains. One chain per agent instance; cross-instance causality is an edge.
CREATE TABLE IF NOT EXISTS agent_events (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL DEFAULT '',
    instance_id text NOT NULL,
    seq bigint NOT NULL,
    kind text NOT NULL,
    boundary text NOT NULL,
    actor text NOT NULL,
    principal text NOT NULL DEFAULT '',
    call_id text NOT NULL DEFAULT '',
    action_id text NOT NULL DEFAULT '',
    occurred_at timestamptz NOT NULL,
    inputs jsonb NOT NULL DEFAULT '[]',
    outputs jsonb NOT NULL DEFAULT '[]',
    checks jsonb NOT NULL DEFAULT '[]',
    capture jsonb NOT NULL DEFAULT '{}',
    payload jsonb NOT NULL,
    prev_hash text NOT NULL,
    hash text NOT NULL,
    schema_version text NOT NULL DEFAULT '',
    UNIQUE (instance_id, seq)
);
CREATE INDEX IF NOT EXISTS agent_events_kind ON agent_events (instance_id, kind, seq);
CREATE INDEX IF NOT EXISTS agent_events_time ON agent_events (occurred_at);
CREATE INDEX IF NOT EXISTS agent_events_task ON agent_events (task_id, occurred_at);
CREATE INDEX IF NOT EXISTS agent_events_turn ON agent_events (turn_id, occurred_at) WHERE turn_id <> '';
CREATE INDEX IF NOT EXISTS agent_events_call ON agent_events (call_id) WHERE call_id <> '';
CREATE INDEX IF NOT EXISTS agent_events_action ON agent_events (action_id) WHERE action_id <> '';
CREATE INDEX IF NOT EXISTS agent_events_payload ON agent_events USING GIN (payload);

-- Task authority chains. Approvals, capability grants and delegations are task facts, not
-- instance facts: a decision issued through one instance is visible to every instance of the task.
CREATE TABLE IF NOT EXISTS task_events (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL,
    instance_id text NOT NULL DEFAULT '',
    seq bigint NOT NULL,
    kind text NOT NULL,
    boundary text NOT NULL,
    actor text NOT NULL,
    principal text NOT NULL DEFAULT '',
    call_id text NOT NULL DEFAULT '',
    action_id text NOT NULL DEFAULT '',
    occurred_at timestamptz NOT NULL,
    checks jsonb NOT NULL DEFAULT '[]',
    payload jsonb NOT NULL,
    prev_hash text NOT NULL,
    hash text NOT NULL,
    schema_version text NOT NULL DEFAULT '',
    UNIQUE (task_id, seq)
);
CREATE INDEX IF NOT EXISTS task_events_kind ON task_events (task_id, kind, seq);
CREATE INDEX IF NOT EXISTS task_events_time ON task_events (occurred_at);
CREATE INDEX IF NOT EXISTS task_events_instance ON task_events (instance_id) WHERE instance_id <> '';

CREATE TABLE IF NOT EXISTS task_authority_states (
    task_id text PRIMARY KEY,
    project_id text NOT NULL,
    version bigint NOT NULL,
    state_hash text NOT NULL,
    head_event text NOT NULL,
    state jsonb NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS task_checkpoints (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL,
    from_seq bigint NOT NULL,
    to_seq bigint NOT NULL,
    event_count bigint NOT NULL,
    head_hash text NOT NULL,
    merkle_root text NOT NULL,
    merkle_algorithm text NOT NULL,
    prev_checkpoint_hash text NOT NULL DEFAULT '',
    key_id text NOT NULL,
    algorithm text NOT NULL,
    signature text NOT NULL,
    final boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS task_checkpoints_task ON task_checkpoints (task_id, to_seq DESC);

-- Content is immutable and project-scoped. A reference records one boundary use; labels, task and
-- instance ownership live there, never on the object, so retained content can be shared safely.
CREATE TABLE IF NOT EXISTS content_objects (
    project_id text NOT NULL,
    hash text NOT NULL,
    bytes bytea NOT NULL,
    media_type text NOT NULL,
    size bigint NOT NULL,
    encrypted boolean NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (project_id, hash)
);
CREATE INDEX IF NOT EXISTS content_objects_created ON content_objects (project_id, created_at);

CREATE TABLE IF NOT EXISTS content_refs (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    object_hash text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    instance_id text NOT NULL DEFAULT '',
    event_id text NOT NULL DEFAULT '',
    role text NOT NULL DEFAULT '',
    media_type text NOT NULL,
    size bigint NOT NULL,
    integrity text NOT NULL,
    confidentiality text NOT NULL,
    provenance jsonb NOT NULL DEFAULT '{}',
    taint jsonb NOT NULL DEFAULT '[]',
    assurance text NOT NULL DEFAULT 'observed',
    retention_class text NOT NULL DEFAULT 'task',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS content_refs_task ON content_refs (project_id, task_id, created_at);
CREATE INDEX IF NOT EXISTS content_refs_instance ON content_refs (project_id, instance_id, created_at);
CREATE INDEX IF NOT EXISTS content_refs_object ON content_refs (project_id, object_hash);
CREATE INDEX IF NOT EXISTS content_refs_event ON content_refs (event_id) WHERE event_id <> '';

CREATE TABLE IF NOT EXISTS lineage_edges (
    source_task_id text NOT NULL DEFAULT '',
    source_event_id text NOT NULL DEFAULT '',
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    from_node text NOT NULL,
    to_node text NOT NULL,
    relation text NOT NULL,
    origin text NOT NULL DEFAULT 'content',
    confidence double precision NOT NULL DEFAULT 1,
    event_id text NOT NULL DEFAULT '',
    rule_version text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (project_id, from_node, to_node, relation)
);
CREATE INDEX IF NOT EXISTS lineage_edges_source ON lineage_edges (project_id, source_task_id) WHERE source_task_id <> '';
CREATE INDEX IF NOT EXISTS lineage_edges_task ON lineage_edges (project_id, task_id);
CREATE INDEX IF NOT EXISTS lineage_edges_created ON lineage_edges (project_id, task_id, created_at);
CREATE INDEX IF NOT EXISTS lineage_edges_to ON lineage_edges (project_id, to_node, relation);
CREATE INDEX IF NOT EXISTS lineage_edges_from ON lineage_edges (project_id, from_node, relation);

CREATE TABLE IF NOT EXISTS agent_instance_states (
    instance_id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    version bigint NOT NULL,
    state_hash text NOT NULL,
    head_event text NOT NULL,
    state jsonb NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS agent_instance_states_task ON agent_instance_states (project_id, task_id);

CREATE TABLE IF NOT EXISTS instance_checkpoints (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    instance_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    from_seq bigint NOT NULL,
    to_seq bigint NOT NULL,
    event_count bigint NOT NULL,
    head_hash text NOT NULL,
    merkle_root text NOT NULL,
    merkle_algorithm text NOT NULL,
    prev_checkpoint_hash text NOT NULL DEFAULT '',
    key_id text NOT NULL,
    algorithm text NOT NULL,
    signature text NOT NULL,
    final boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS instance_checkpoints_instance ON instance_checkpoints (instance_id, to_seq DESC);

CREATE TABLE IF NOT EXISTS model_calls (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    task_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL DEFAULT '',
    agent_instance_id text NOT NULL DEFAULT '',
    call_seq bigint NOT NULL DEFAULT 0,
    agent_key_id text NOT NULL,
    client_format text NOT NULL DEFAULT '',
    client_family text NOT NULL DEFAULT '',
    client_session_id text NOT NULL DEFAULT '',
    client_agent_id text NOT NULL DEFAULT '',
    client_parent_agent_id text NOT NULL DEFAULT '',
    operation text NOT NULL DEFAULT 'generation',
    purpose text NOT NULL DEFAULT 'unknown',
    purpose_source text NOT NULL DEFAULT 'default',
    lane text NOT NULL DEFAULT 'main',
    upstream_format text NOT NULL DEFAULT '',
    public_model text NOT NULL DEFAULT '',
    model_id text NOT NULL DEFAULT '',
    upstream_model text NOT NULL DEFAULT '',
    channel_id text NOT NULL DEFAULT '',
    route_id text NOT NULL DEFAULT '',
    resolution text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'running',
    outcome text NOT NULL DEFAULT '',
    error_code text NOT NULL DEFAULT '',
    stream boolean NOT NULL DEFAULT false,
    first_token_milliseconds integer NOT NULL DEFAULT 0,
    duration_milliseconds integer NOT NULL DEFAULT 0,
    input_tokens bigint NOT NULL DEFAULT 0,
    output_tokens bigint NOT NULL DEFAULT 0,
    cache_read_tokens bigint NOT NULL DEFAULT 0,
    cache_write_tokens bigint NOT NULL DEFAULT 0,
    reasoning_tokens bigint NOT NULL DEFAULT 0,
    usage_known boolean NOT NULL DEFAULT false,
    cost_micros bigint,
    currency text NOT NULL DEFAULT '',
    redaction_values integer NOT NULL DEFAULT 0,
    redaction_labels jsonb NOT NULL DEFAULT '[]',
    redaction_value_ids jsonb NOT NULL DEFAULT '[]',
    max_severity text NOT NULL DEFAULT '',
    losses jsonb NOT NULL DEFAULT '[]',
    repairs jsonb NOT NULL DEFAULT '[]',
    attempts integer NOT NULL DEFAULT 0,
    response_id text NOT NULL DEFAULT '',
    response_store boolean NOT NULL DEFAULT false,
    response_deleted_at timestamptz,
    parent_call_id text NOT NULL DEFAULT '',
    parent_source text NOT NULL DEFAULT '',
    previous_response_id text NOT NULL DEFAULT '',
    conversation_hash text NOT NULL DEFAULT '',
    history_prefix text NOT NULL DEFAULT '',
    definition_fingerprint text NOT NULL DEFAULT '',
    request_content text NOT NULL DEFAULT '',
    response_content text NOT NULL DEFAULT '',
    tool_call_ids jsonb NOT NULL DEFAULT '[]',
    event_count bigint NOT NULL DEFAULT 0,
    finding_count integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    terminated_at timestamptz,
    CONSTRAINT model_calls_operation CHECK (operation IN (
        'generation','count_tokens','models','model','responses_retrieve',
        'responses_input_items','responses_cancel','responses_delete','embeddings','moderations'
    )),
    CONSTRAINT model_calls_purpose CHECK (purpose IN (
        'chat','subagent','compaction','title','memory','count_tokens','model_list','embedding',
        'moderation','unknown'
    )),
    CONSTRAINT model_calls_purpose_source CHECK (purpose_source IN ('declared','heuristic','default')),
    CONSTRAINT model_calls_lane CHECK (lane IN ('main','side','auxiliary')),
    CONSTRAINT model_calls_state CHECK (state IN ('running','completed','failed','cancelled','interrupted')),
    CONSTRAINT model_calls_outcome CHECK (outcome IN (
        '','ok','blocked','rejected','client_error','upstream_error','unsupported','not_found',
        'rate_limited','cancelled','internal_error'
    )),
    CONSTRAINT model_calls_resolution CHECK (resolution IN ('','exact','alias','explicit','fallback'))
);
CREATE INDEX IF NOT EXISTS model_calls_created ON model_calls (created_at);
CREATE INDEX IF NOT EXISTS model_calls_project_created ON model_calls (project_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS model_calls_project_lane_created ON model_calls (project_id, lane, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS model_calls_project_operation ON model_calls (project_id, operation, created_at DESC);
CREATE INDEX IF NOT EXISTS model_calls_task ON model_calls (task_id, created_at, id);
CREATE INDEX IF NOT EXISTS model_calls_turn ON model_calls (turn_id, created_at) WHERE turn_id <> '';
CREATE INDEX IF NOT EXISTS model_calls_instance ON model_calls (agent_instance_id, call_seq, id);
CREATE INDEX IF NOT EXISTS model_calls_agent ON model_calls (agent_key_id, created_at DESC);
CREATE INDEX IF NOT EXISTS model_calls_agent_conversation ON model_calls (agent_key_id, conversation_hash) WHERE conversation_hash <> '';
CREATE INDEX IF NOT EXISTS model_calls_agent_response ON model_calls (agent_key_id, response_id) WHERE response_id <> '';
CREATE INDEX IF NOT EXISTS model_calls_project_severity ON model_calls (project_id, max_severity, created_at DESC) WHERE max_severity <> '';
CREATE INDEX IF NOT EXISTS model_calls_tool_calls ON model_calls USING GIN (tool_call_ids);
CREATE INDEX IF NOT EXISTS model_calls_parent ON model_calls (parent_call_id) WHERE parent_call_id <> '';
CREATE INDEX IF NOT EXISTS model_calls_task_created ON model_calls (project_id, task_id, created_at);
CREATE INDEX IF NOT EXISTS model_calls_running ON model_calls (created_at) WHERE state = 'running';

-- Item fingerprints of stored calls. The lineage resolver uses this inverted index to find earlier
-- calls that share content with a new request; the candidate list stays bounded by the resolver.
CREATE TABLE IF NOT EXISTS call_fingerprints (
    project_id text NOT NULL,
    agent_key_id text NOT NULL,
    call_id text NOT NULL,
    section text NOT NULL,
    fingerprint text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (call_id, section, fingerprint),
    CONSTRAINT call_fingerprints_section CHECK (section IN ('request','response'))
);
CREATE INDEX IF NOT EXISTS call_fingerprints_lookup ON call_fingerprints (project_id, agent_key_id, fingerprint, created_at DESC);
CREATE INDEX IF NOT EXISTS call_fingerprints_created ON call_fingerprints (project_id, created_at);

CREATE TABLE IF NOT EXISTS model_attempts (
    call_id text NOT NULL REFERENCES model_calls(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
    attempt integer NOT NULL,
    channel_id text NOT NULL DEFAULT '',
    channel_name text NOT NULL DEFAULT '',
    model_id text NOT NULL DEFAULT '',
    upstream_model text NOT NULL DEFAULT '',
    format text NOT NULL DEFAULT '',
    result text NOT NULL DEFAULT 'running',
    error_code text NOT NULL DEFAULT '',
    duration_milliseconds integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (call_id, attempt)
);

CREATE TABLE IF NOT EXISTS tool_calls (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL DEFAULT '',
    agent_instance_id text NOT NULL DEFAULT '',
    model_call_id text NOT NULL DEFAULT '',
    tool_call_id text NOT NULL DEFAULT '',
    name text NOT NULL DEFAULT '',
    kind text NOT NULL DEFAULT '',
    execution text NOT NULL DEFAULT 'client',
    arguments_content text NOT NULL DEFAULT '',
    arguments_hash text NOT NULL DEFAULT '',
    target text NOT NULL DEFAULT '',
    sink text NOT NULL DEFAULT '',
    invocation_hash text NOT NULL DEFAULT '',
    lifecycle text NOT NULL DEFAULT 'proposed',
    error_code text NOT NULL DEFAULT '',
    result_id text NOT NULL DEFAULT '',
    parent_tool_call_id text NOT NULL DEFAULT '',
    delegation_instance_id text NOT NULL DEFAULT '',
    required_capabilities jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    ended_at timestamptz,
    CONSTRAINT tool_calls_execution CHECK (execution IN ('client','server','provider')),
    CONSTRAINT tool_calls_lifecycle CHECK (lifecycle IN (
        'proposed','authorized','blocked','awaiting_approval','executing','executed','failed',
        'unobserved','interrupted'
    ))
);
CREATE INDEX IF NOT EXISTS tool_calls_task ON tool_calls (task_id, created_at, id);
CREATE INDEX IF NOT EXISTS tool_calls_instance ON tool_calls (agent_instance_id, created_at, id);
CREATE INDEX IF NOT EXISTS tool_calls_model_call ON tool_calls (model_call_id);
CREATE INDEX IF NOT EXISTS tool_calls_tool_id ON tool_calls (project_id, tool_call_id) WHERE tool_call_id <> '';
CREATE INDEX IF NOT EXISTS tool_calls_delegation ON tool_calls (delegation_instance_id) WHERE delegation_instance_id <> '';

CREATE TABLE IF NOT EXISTS tool_results (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL DEFAULT '',
    agent_instance_id text NOT NULL DEFAULT '',
    model_call_id text NOT NULL DEFAULT '',
    tool_call_id text NOT NULL DEFAULT '',
    result_content text NOT NULL DEFAULT '',
    is_error boolean NOT NULL DEFAULT false,
    matched_tool_call_id text NOT NULL DEFAULT '',
    value_keys text[] NOT NULL DEFAULT '{}',
    status text NOT NULL DEFAULT 'matched',
    created_at timestamptz NOT NULL,
    CONSTRAINT tool_results_status CHECK (status IN ('matched','unmatched','duplicate'))
);
CREATE INDEX IF NOT EXISTS tool_results_task ON tool_results (task_id, created_at, id);
CREATE INDEX IF NOT EXISTS tool_results_instance ON tool_results (agent_instance_id, created_at, id);
CREATE INDEX IF NOT EXISTS tool_results_tool_id ON tool_results (project_id, tool_call_id) WHERE tool_call_id <> '';
CREATE INDEX IF NOT EXISTS tool_results_values ON tool_results USING gin (value_keys) WHERE status = 'matched';
CREATE INDEX IF NOT EXISTS tool_results_matched ON tool_results (matched_tool_call_id) WHERE matched_tool_call_id <> '';

CREATE TABLE IF NOT EXISTS decisions (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL DEFAULT '',
    agent_instance_id text NOT NULL DEFAULT '',
    action_id text NOT NULL DEFAULT '',
    action_kind text NOT NULL DEFAULT 'model_call',
    gate text NOT NULL DEFAULT '',
    phase text NOT NULL DEFAULT '',
    blocked boolean NOT NULL DEFAULT false,
    terminal boolean NOT NULL DEFAULT false,
    code text NOT NULL DEFAULT '',
    severity text NOT NULL DEFAULT 'info',
    reason text NOT NULL DEFAULT '',
    call_id text NOT NULL DEFAULT '',
    checks jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS decisions_task ON decisions (task_id, created_at);
CREATE INDEX IF NOT EXISTS decisions_instance ON decisions (agent_instance_id, created_at);
CREATE INDEX IF NOT EXISTS decisions_action ON decisions (action_id) WHERE action_id <> '';

CREATE TABLE IF NOT EXISTS approvals (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    agent_instance_id text NOT NULL DEFAULT '',
    action_id text NOT NULL DEFAULT '',
    invocation_hash text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    approver text NOT NULL DEFAULT '',
    requested_by text NOT NULL DEFAULT '',
    expires_at timestamptz,
    execution_count bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT approvals_state CHECK (state IN ('pending','granted','denied','consumed','expired'))
);
CREATE INDEX IF NOT EXISTS approvals_task ON approvals (task_id, created_at);
CREATE INDEX IF NOT EXISTS approvals_invocation ON approvals (task_id, invocation_hash) WHERE invocation_hash <> '';
CREATE INDEX IF NOT EXISTS approvals_pending ON approvals (project_id, task_id, state);

CREATE TABLE IF NOT EXISTS capability_grants (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL,
    instance_id text NOT NULL,
    parent_instance_id text NOT NULL DEFAULT '',
    parent_token text NOT NULL DEFAULT '',
    approval_id text NOT NULL DEFAULT '',
    capability text NOT NULL,
    source text NOT NULL,
    constraints jsonb NOT NULL DEFAULT '{}',
    intent_hash text NOT NULL DEFAULT '',
    token jsonb NOT NULL DEFAULT '{}',
    key_id text NOT NULL DEFAULT '',
    issued_at timestamptz NOT NULL,
    expires_at timestamptz,
    used bigint NOT NULL DEFAULT 0,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS capability_grants_task ON capability_grants (task_id, created_at);
CREATE INDEX IF NOT EXISTS capability_grants_instance ON capability_grants (instance_id);
CREATE INDEX IF NOT EXISTS capability_grants_capability ON capability_grants (task_id, capability);

CREATE TABLE IF NOT EXISTS delegations (
    task_id text NOT NULL,
    child_instance text NOT NULL,
    project_id text NOT NULL,
    parent_instance text NOT NULL,
    tool_call_id text NOT NULL DEFAULT '',
    capabilities jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (task_id, child_instance)
);
CREATE INDEX IF NOT EXISTS delegations_parent ON delegations (task_id, parent_instance);

CREATE TABLE IF NOT EXISTS findings (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    instance_id text NOT NULL DEFAULT '',
    event_id text NOT NULL,
    call_id text NOT NULL DEFAULT '',
    fingerprint text NOT NULL,
    code text NOT NULL,
    origin text NOT NULL DEFAULT '',
    trust text NOT NULL DEFAULT '',
    sink text NOT NULL DEFAULT '',
    axes jsonb NOT NULL DEFAULT '{}',
    severity text NOT NULL DEFAULT 'info',
    confidence double precision NOT NULL DEFAULT 0,
    detector_id text NOT NULL DEFAULT '',
    detector_version text NOT NULL DEFAULT '',
    catalogue_version text NOT NULL DEFAULT '',
    taxonomy_version text NOT NULL DEFAULT '',
    evidence jsonb NOT NULL DEFAULT '[]',
    attribution jsonb NOT NULL DEFAULT '[]',
    flow jsonb,
    invariant text NOT NULL DEFAULT '',
    transfer text NOT NULL DEFAULT '',
    control text NOT NULL DEFAULT '',
    content_refs jsonb NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL,
    UNIQUE (instance_id, event_id, fingerprint)
);
CREATE INDEX IF NOT EXISTS findings_project ON findings (project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS findings_project_task ON findings (project_id, task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS findings_task ON findings (task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS findings_instance ON findings (instance_id, event_id);
CREATE INDEX IF NOT EXISTS findings_call ON findings (call_id) WHERE call_id <> '';

CREATE TABLE IF NOT EXISTS lineage_assignments (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    agent_key_id text NOT NULL,
    call_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    turn_id text NOT NULL DEFAULT '',
    agent_instance_id text NOT NULL DEFAULT '',
    parent_instance_id text NOT NULL DEFAULT '',
    parent_call_id text NOT NULL DEFAULT '',
    parent_source text NOT NULL DEFAULT '',
    origin text NOT NULL DEFAULT 'none',
    score double precision NOT NULL DEFAULT 0,
    unresolved boolean NOT NULL DEFAULT false,
    delegation boolean NOT NULL DEFAULT false,
    duration_micros bigint NOT NULL DEFAULT 0,
    candidates jsonb NOT NULL DEFAULT '[]',
    reasons jsonb NOT NULL DEFAULT '[]',
    rule_version text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS lineage_assignments_call ON lineage_assignments (call_id);
CREATE INDEX IF NOT EXISTS lineage_assignments_task ON lineage_assignments (task_id, created_at);
CREATE INDEX IF NOT EXISTS lineage_assignments_project_task ON lineage_assignments (project_id, task_id, created_at);
CREATE INDEX IF NOT EXISTS lineage_assignments_project_duration ON lineage_assignments (project_id, duration_micros);
CREATE INDEX IF NOT EXISTS lineage_assignments_project_unresolved ON lineage_assignments (project_id, created_at) WHERE unresolved;

CREATE TABLE IF NOT EXISTS annotations (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    actor_user_id text NOT NULL,
    kind text NOT NULL,
    subject_type text NOT NULL,
    subject_id text NOT NULL,
    target_id text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    CONSTRAINT annotations_kind CHECK (kind IN ('merge','split','reassign')),
    CONSTRAINT annotations_subject CHECK (subject_type IN ('task','turn','call','agent_instance'))
);
CREATE INDEX IF NOT EXISTS annotations_task ON annotations (project_id, task_id, created_at);
CREATE INDEX IF NOT EXISTS annotations_project_created ON annotations (project_id, created_at, id);

CREATE TABLE IF NOT EXISTS decision_model_configs (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    enabled boolean NOT NULL DEFAULT false,
    kind text NOT NULL,
    endpoint text NOT NULL DEFAULT '',
    model text NOT NULL,
    timeout_seconds integer NOT NULL DEFAULT 20,
    allow_private boolean NOT NULL DEFAULT false,
    daily_token_budget bigint NOT NULL DEFAULT 0,
    authorize_below double precision NOT NULL DEFAULT 0.15,
    updated_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS decision_model_usage (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    day text NOT NULL,
    tokens bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, day)
);

CREATE TABLE IF NOT EXISTS traffic_rollups (
    bucket_start timestamptz NOT NULL,
    bucket_size text NOT NULL,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    channel_id text NOT NULL DEFAULT '',
    model text NOT NULL DEFAULT '',
    calls bigint NOT NULL DEFAULT 0,
    errors bigint NOT NULL DEFAULT 0,
    blocked bigint NOT NULL DEFAULT 0,
    input_tokens bigint NOT NULL DEFAULT 0,
    output_tokens bigint NOT NULL DEFAULT 0,
    duration_p95 bigint NOT NULL DEFAULT 0,
    redaction_values bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (bucket_start, bucket_size, project_id, channel_id, model)
);
CREATE INDEX IF NOT EXISTS traffic_rollups_project ON traffic_rollups (project_id, bucket_size, bucket_start DESC);

CREATE TABLE IF NOT EXISTS operation_logs (
    id text PRIMARY KEY,
    user_id text REFERENCES users(id) ON DELETE SET NULL,
    username text NOT NULL DEFAULT '',
    action text NOT NULL,
    project_id text NOT NULL DEFAULT '',
    detail jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS operation_logs_created ON operation_logs (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS operation_logs_project ON operation_logs (project_id, created_at DESC);

CREATE TABLE IF NOT EXISTS quota_usage (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    day text NOT NULL,
    used bigint NOT NULL DEFAULT 0,
    reserved bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, day)
);

CREATE TABLE IF NOT EXISTS secrets (
    id text PRIMARY KEY,
    project_id text NOT NULL DEFAULT '',
    kind text NOT NULL,
    owner_id text NOT NULL,
    sealed text NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (kind, owner_id),
    CONSTRAINT secrets_kind CHECK (kind IN ('channel_key','decision_model'))
);
CREATE INDEX IF NOT EXISTS secrets_project ON secrets (project_id);

-- One row per append attempt that reached the database. A retry of the same attempt names the same
-- key, so a connection that dropped after commit is recognised rather than replayed.
CREATE TABLE IF NOT EXISTS append_receipts (
    idempotency_key text PRIMARY KEY,
    project_id text NOT NULL,
    instance_id text NOT NULL DEFAULT '',
    task_id text NOT NULL DEFAULT '',
    first_event_id text NOT NULL DEFAULT '',
    event_count integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS system_state (
    id integer PRIMARY KEY,
    schema_fingerprint text NOT NULL
);

-- One watermark per granularity is the only boundary between pre-aggregated buckets and the calls
-- table. A bucket at or after the watermark is still open, so the read model completes it from
-- model_calls instead of adding a rollup row and a call count for the same request.
CREATE TABLE IF NOT EXISTS rollup_watermarks (
    bucket_size text PRIMARY KEY,
    watermark timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
