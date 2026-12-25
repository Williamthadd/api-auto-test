-- The script that turns an uploaded file (xlsx, csv) into request bodies:
-- {"language": "python" | "javascript", "source": "..."}. It runs in the browser
-- of whoever sends the file; the API only stores it.
ALTER TABLE requests ADD COLUMN file_script JSON NULL AFTER hooks_script;
