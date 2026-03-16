-- 为 env_environment 表添加 backend 字段
-- 枚举值: sandbox / k8s / standard / faas / local，默认 sandbox
-- 放在 deploy_type 之后

ALTER TABLE env_environment
    ADD COLUMN backend VARCHAR(32) NOT NULL DEFAULT 'sandbox'
    COMMENT '后端容器类型: sandbox / k8s / standard / faas / local'
    AFTER deploy_type;

-- 可选：为 backend 字段添加索引（如果需要按 backend 查询）
-- ALTER TABLE env_environment ADD INDEX idx_backend (backend);
