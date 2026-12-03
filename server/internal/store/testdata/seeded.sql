-- A small world: Ada, one project with four services placed on five
-- servers no agent has reported from yet, and each service's active
-- deployment. Services are Kaji apps "svc-<id>".
INSERT INTO users VALUES(1,'Ada','ada@example.com','$2a$04$Ab3tFzae/O.69hWXYNC90uLlNffJnrrwJo58eK2nghoGHhqtvxHum','2026-12-01 14:23:11.083051','2026-12-01 14:23:11.083051');
INSERT INTO accounts VALUES(1,'Singapore',1.35,103.82,'2026-12-01 14:23:11.086312','2026-12-01 14:23:11.086882');
INSERT INTO servers (id, name, hostname, labels, roles, mesh_index, node_index, created_at, updated_at) VALUES
  (1,'web-2.example.com','web-2.example.com','{}','["node"]',1,1,'2026-12-01 14:23:11.588624','2026-12-01 14:23:11.588624'),
  (2,'api-1.example.com','api-1.example.com','{}','["node"]',2,2,'2026-12-01 14:23:11.589350','2026-12-01 14:23:11.589350'),
  (3,'web-1.example.com','web-1.example.com','{}','["node"]',3,3,'2026-12-01 14:23:11.595659','2026-12-01 14:23:11.595659'),
  (4,'jobs-1.example.com','jobs-1.example.com','{}','["node"]',4,4,'2026-12-01 14:23:11.597988','2026-12-01 14:23:11.597988'),
  (5,'staging-1.example.com','staging-1.example.com','{}','["node"]',5,5,'2026-12-01 14:23:11.602749','2026-12-01 14:23:11.602749');
INSERT INTO projects VALUES(1,'Infra','2026-12-01 14:23:11.610275','2026-12-01 14:23:11.610275');
INSERT INTO services (id, project_id, name, settings, server_id, domain, created_at, updated_at) VALUES
  (1,1,'api','{"source":{"kind":"repo","repo":"example/api","branch":"main"},"port":8080,"restart":{"policy":"on-failure","max_retries":10},"auto_deploy":true}',1,'api.example.com','2026-12-01 14:23:11.61','2026-12-01 14:23:11.61'),
  (2,1,'blog','{"source":{"kind":"repo","repo":"example/blog","branch":"main"},"port":8080,"restart":{"policy":"on-failure","max_retries":10},"auto_deploy":true}',3,'blog.example.com','2026-12-01 14:23:11.61','2026-12-01 14:23:11.61'),
  (3,1,'web','{"source":{"kind":"repo","repo":"example/web","branch":"main"},"port":8080,"restart":{"policy":"on-failure","max_retries":10},"auto_deploy":true}',3,'shop.example.com','2026-12-01 14:23:11.61','2026-12-01 14:23:11.61'),
  (4,1,'web-staging','{"source":{"kind":"repo","repo":"example/web","branch":"staging"},"port":8080,"restart":{"policy":"on-failure","max_retries":10},"auto_deploy":true}',5,'staging.shop.example.com','2026-12-01 14:23:11.61','2026-12-01 14:23:11.61');
INSERT INTO deployments (id, service_id, kind, commit_sha, commit_message, image, settings, status, created_at, finished_at) VALUES
  (1,1,'push','85c4d1f7faee4102377baeaae41e5d59e580484f','Change the api','10.210.0.9:5000/1-1:85c4d1f','{}','active','2026-12-01 13:23:11','2026-12-01 13:25:11'),
  (2,2,'push','e8cda61540934e056d52af6999c255d491e04faa','Change the blog','10.210.0.9:5000/1-2:e8cda61','{}','active','2026-12-01 13:23:11','2026-12-01 13:25:11'),
  (3,3,'push','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','Release v41','10.210.0.9:5000/1-3:v41','{}','removed','2026-12-01 12:23:11','2026-12-01 12:25:11'),
  (4,3,'push','cccccccccccccccccccccccccccccccccccccccc','Release v42','10.210.0.9:5000/1-3:v42','{}','active','2026-12-01 13:23:11','2026-12-01 13:25:11'),
  (5,4,'push','cac050e5cdb9599e3c49408135d49941ac083696','Change staging','10.210.0.9:5000/1-4:cac050e','{}','active','2026-12-01 13:23:11','2026-12-01 13:25:11');
INSERT INTO events VALUES(1,NULL,'deployment.active','Service',3,'{"summary":"web went live at v42","deployment":4}','2026-12-01 13:25:11');
