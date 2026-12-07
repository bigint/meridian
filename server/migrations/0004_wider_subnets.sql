-- Each node's containers have a /22 of 10.0.0.0/8 now, not a /24 of
-- 10.211.0.0/16: room for 16383 nodes of 1022 containers each. A node keeps
-- its index, which names its new subnet.
ALTER TABLE servers DROP CONSTRAINT servers_node_index_check;
ALTER TABLE servers ADD CONSTRAINT servers_node_index_check CHECK (node_index BETWEEN 1 AND 16383);
ALTER TABLE servers DROP CONSTRAINT servers_former_node_index_check;
ALTER TABLE servers ADD CONSTRAINT servers_former_node_index_check CHECK (former_node_index BETWEEN 1 AND 16383);
