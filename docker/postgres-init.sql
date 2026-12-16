-- Runs once, when the Compose db volume is first created.
-- The test suite uses its own database so it never touches development data.
CREATE DATABASE pannier_test;
