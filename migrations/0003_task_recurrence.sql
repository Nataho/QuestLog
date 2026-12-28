ALTER TABLE tasks ADD COLUMN recurrence TEXT NOT NULL DEFAULT 'none';
ALTER TABLE tasks ADD COLUMN recurrence_days TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN recurrence_end TEXT;
ALTER TABLE tasks ADD COLUMN recurrence_template_id INTEGER REFERENCES tasks(id) ON DELETE CASCADE;
CREATE INDEX tasks_recurrence_template_idx ON tasks(recurrence_template_id, scheduled_date);
CREATE UNIQUE INDEX tasks_recurrence_occurrence_idx ON tasks(recurrence_template_id, scheduled_date) WHERE recurrence_template_id IS NOT NULL;
