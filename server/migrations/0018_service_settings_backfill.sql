-- Settings stored before a service could set its health check timeout,
-- auto deploy, one node, memory or CPU limit lack those keys. Give every
-- stored copy each key, with the value Meridian read for a missing one, so
-- the settings always carry them. Keys already there are kept.
UPDATE services
SET settings = jsonb_build_object(
      'health_timeout', 60, 'auto_deploy', false, 'one_node', false,
      'memory_mib', 0, 'cpu_millicores', 0) || settings;

UPDATE services
SET draft = jsonb_build_object(
      'health_timeout', 60, 'auto_deploy', false, 'one_node', false,
      'memory_mib', 0, 'cpu_millicores', 0) || draft
WHERE draft IS NOT NULL;

UPDATE deployments
SET settings = jsonb_build_object(
      'health_timeout', 60, 'auto_deploy', false, 'one_node', false,
      'memory_mib', 0, 'cpu_millicores', 0) || settings;
