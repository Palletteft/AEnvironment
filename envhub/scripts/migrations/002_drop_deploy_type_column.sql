-- 删除 env_environment 表的 deploy_type 字段
-- 该字段已被 backend 字段完全替代，无任何业务逻辑引用

ALTER TABLE env_environment DROP INDEX idx_deploy_type;
ALTER TABLE env_environment DROP COLUMN deploy_type;
