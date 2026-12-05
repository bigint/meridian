-- Registry credentials belong to one registry: the host, and port, they were
-- given for, in lower case, Docker Hub by any of its names as docker.io.
-- They sign in only to an image on that registry; an image on another is
-- pulled without them, so a switch to another registry never hands them to
-- it. Docker binds a sign-in to its server address the same way.
ALTER TABLE registry_credentials ADD COLUMN registry TEXT;

-- Credentials kept so far were for the service's image: the one that runs,
-- else the one staged. The registry is the reference's first part when it
-- has a dot or a port, or is localhost, and more follows; else Docker Hub.
UPDATE registry_credentials AS c
   SET registry = CASE
       WHEN s.image LIKE '%/%'
         AND (split_part(s.image, '/', 1) ~ '[.:]' OR split_part(s.image, '/', 1) = 'localhost')
         AND lower(split_part(s.image, '/', 1)) <> 'index.docker.io'
         THEN lower(split_part(s.image, '/', 1))
       ELSE 'docker.io'
     END
  FROM (
    SELECT id,
           COALESCE(NULLIF(settings -> 'source' ->> 'image', ''),
                    NULLIF(draft -> 'source' ->> 'image', '')) AS image
      FROM services
  ) AS s
 WHERE s.id = c.service_id AND s.image IS NOT NULL;

-- A repository service's credentials were never used: they go.
DELETE FROM registry_credentials WHERE registry IS NULL;

ALTER TABLE registry_credentials
  ALTER COLUMN registry SET NOT NULL,
  ADD CONSTRAINT registry_credentials_registry_check CHECK (registry <> '');
