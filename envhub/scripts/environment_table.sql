-- AEnv 环境注册表（根据业务需要补充了 status、resource_version，并修正建表语句中的逗号）
-- 执行前请创建数据库并使用: USE your_database;

CREATE TABLE IF NOT EXISTS env_environment (
    -- Identity
    id BIGINT(20) NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '环境唯一ID',
    name VARCHAR(256) NOT NULL COMMENT '环境名称',
    version VARCHAR(64) NOT NULL COMMENT '环境语义版本',
    deploy_type VARCHAR(64) NOT NULL DEFAULT 'docker' COMMENT '部署类型，例如 docker / k8s / firecracker / local',
    backend VARCHAR(32) NOT NULL DEFAULT 'sandbox' COMMENT '后端容器类型: sandbox / k8s / standard / faas / local',
    owner VARCHAR(64) NOT NULL DEFAULT '' COMMENT '环境所有者',

    -- Metadata
    description VARCHAR(512) DEFAULT NULL COMMENT '环境描述',
    code_url VARCHAR(4000) DEFAULT NULL COMMENT '环境代码地址，git url',

    -- Flexible fields (JSON)
    tags JSON DEFAULT NULL COMMENT '标签数组，例如 ["rl","sandbox"]，静态，业务视角',
    artifacts JSON DEFAULT NULL COMMENT 'Artifact 列表 [{"name":"xxx","type":"docker","url":"..."}]',

    -- Configuration
    build_config JSON DEFAULT NULL COMMENT '构建配置',
    test_config JSON DEFAULT NULL COMMENT '测试配置',
    deploy_config JSON DEFAULT NULL COMMENT '部署配置',

    -- Capabilities / Actions
    tools JSON DEFAULT NULL COMMENT '环境可执行工具声明，例如 call_tool等',

    -- Status & optimistic lock
    status VARCHAR(32) NOT NULL DEFAULT 'Init' COMMENT '环境状态',
    resource_version BIGINT(20) NOT NULL DEFAULT 1 COMMENT '资源版本，用于乐观锁',

    -- Audit
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',

    -- Indexes
    UNIQUE KEY uk_name_version (name, version),
    INDEX idx_deploy_type (deploy_type),
    INDEX idx_status (status),
    INDEX idx_owner (owner)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='AEnv 环境注册表';
