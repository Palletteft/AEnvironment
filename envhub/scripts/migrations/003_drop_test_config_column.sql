-- 删除 env_environment 表的 test_config 字段
-- 该字段从未被任何业务逻辑消费，纯数据透传，可安全删除

ALTER TABLE env_environment DROP COLUMN test_config;
