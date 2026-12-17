CREATE TABLE IF NOT EXISTS upload_parts (
  user_id text NOT NULL,
  upload_id text NOT NULL,
  part integer NOT NULL,
  data bytea NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, upload_id, part)
);
CREATE INDEX IF NOT EXISTS upload_parts_expiry ON upload_parts(created_at);
