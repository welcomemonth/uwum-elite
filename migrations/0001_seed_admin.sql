-- Seeds the first super_admin so a fresh deployment has someone who can log in.
-- Credentials: admin / admin (local development throwaway credential).
INSERT INTO admins (id, created_at, updated_at, username, name, password_hash, role, status)
SELECT
  '01920000-0000-7000-8000-000000000001',
  NOW(),
  NOW(),
  'admin',
  'admin',
  '$2a$10$HVdqJaqApfGNMIn0SzInd.2l7AH4lg7.OrU1vRFlWqmOazgtTwZKW',
  'super_admin',
  'active'
FROM DUAL
WHERE NOT EXISTS (
  SELECT 1 FROM admins WHERE username = 'admin'
);
