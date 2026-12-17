ALTER TABLE conversation_summaries ADD COLUMN IF NOT EXISTS user_context TEXT NOT NULL DEFAULT '';
