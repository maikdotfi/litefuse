CREATE TABLE traces (
  id          TEXT PRIMARY KEY,     -- OTel trace id (hex)
  name        TEXT,
  user_id     TEXT,
  session_id  TEXT,
  start_time  INTEGER NOT NULL,     -- unix nanos
  end_time    INTEGER,
  metadata    TEXT,                 -- JSON
  tags        TEXT                  -- JSON array
);

CREATE TABLE observations (
  id            TEXT PRIMARY KEY,   -- OTel span id
  trace_id      TEXT NOT NULL REFERENCES traces(id),
  parent_id     TEXT,               -- parent span id, NULL = root
  type          TEXT NOT NULL,      -- 'span' | 'generation' | 'tool' | 'event'
  name          TEXT,
  start_time    INTEGER NOT NULL,   -- unix nanos
  end_time      INTEGER,
  status        TEXT,               -- 'ok' | 'error'
  status_msg    TEXT,
  model         TEXT,
  model_params  TEXT,               -- JSON
  input         TEXT,               -- JSON/text
  output        TEXT,               -- JSON/text
  input_tokens  INTEGER,
  output_tokens INTEGER,
  cost          REAL,
  metadata      TEXT                -- JSON: passthrough of unmapped attrs
);

CREATE INDEX idx_obs_trace   ON observations(trace_id);
CREATE INDEX idx_obs_parent  ON observations(parent_id);
CREATE INDEX idx_traces_time ON traces(start_time);
CREATE INDEX idx_traces_sess ON traces(session_id);
CREATE INDEX idx_traces_user ON traces(user_id);
CREATE INDEX idx_obs_model   ON observations(model);
