-- ============================================================================
-- Aggrelay 全量基线：迁移版本台账（由迁移文件 SHA-256 自动生成，禁止手工修改）
-- 目标 PostgreSQL 18.7 / UTF-8。
-- ============================================================================

BEGIN;

INSERT INTO schema_migrations (version, checksum) VALUES
    ('0001_users', '4a1282bf5038da549c91966f2c36102bc0e2a4c1ffdd78c3654805718d7a055b'),
    ('0002_audit_logs', 'b62ea65ae894b140ccab3177236011e4f4c71864e6d7f3eb22f7197caa4e9de9'),
    ('0003_casbin_rule', '6465153a211d4ecba28557b45619b1194e6ac3239879d763e6137c319a62b4af'),
    ('0004_idempotency_keys', '4148c874d13b0d0021d2772d4bd67626395558a51dc25be41ac36d30816d28c7'),
    ('0005_security_events', '9dc0b532eb8935c5bae9ec590a51824cd5c550ff71d774d7368e731587a51914'),
    ('0006_files', 'fa30a9d9b47ec51e8a0c4408f602ef2a0b7b39e8768e3c58d917ff66be74af0a'),
    ('0007_files_soft_delete', '9e0450326e464577d6c127a7cfb9faedb23da64ce4a6099f52534eb702f9ae68'),
    ('0008_files_deleted_at', '8a9e7cb135c593e90669028b31a1d672e526c1a94e6c9f11096b2c5f31410d54'),
    ('0009_upload_sessions', '3201e211c4d219395f0a2fece7ef44f2dd57f576c3f19a905ab3894982343d8f'),
    ('0010_tasks', 'e6b7edfaa0803feec58913a9786ad1b2397c76df8f0891236594c1538475dbf9'),
    ('0011_event_outbox_webhook_inbox', '5b31d15b896a092a33a36e1bd5d392c77e3f8f30ceec2baab9aab3f3d1fd91fb'),
    ('0012_notifications', 'a4ef76b01fa70f2830ae6cc32ac5df159c69c7a9945ec6a2867b1c2aca0b36a1'),
    ('0013_registration', '6d6a252b3129113d9146e3a99b1f53e037ab722249cd3d7cd8e44e5832ef28ff'),
    ('0014_role_policies', 'f24311540992147f3751e86a281fa6acc7d321b27e88775d0ff82b92016c50f1'),
    ('0016_admin_configurable', '462919fdd206ff8c4e05b1b8a1267a6cb99eb98fd326fd131a400aad3ba005e2'),
    ('0017_admin_policy_baseline', '855bf6e843be1b09a9eaf139e6441ade2e2ee45f04008d0c976a88c902e62710'),
    ('0018_user_extensions', '9d026952fa83de2eca26d6dba6816130f1a880adcd71a8ef0a4e601860accaf6'),
    ('0019_user_extension_policy_baseline', '101c787895f008f190d533a06571666d77bc85f8c9923df3ec0f86df57a5254f'),
    ('0020_mfa_challenge_jtis', '0db6cf96397d1ac4c2deea9c5e31305d05896eb55e1d999e7b71141c6122b579'),
    ('0021_casbin_policy_version', '0bdf9445c43b029e9e2281c51daeefdf9705e4bbd420bffc5fa5217c3c1aeff1'),
    ('0022_user_security_epoch', 'c9e3d625fedb830ee28bd6c7949ddb0d27b211485711fba94ea4463fed06b7a2'),
    ('0023_platform_module_catalog', '512d74fc4e13d65c6a930ce42aea3de5a622fca40515eef12ce8390d39413788'),
    ('0024_role_model_super_admin', '25a9c46413509209dfbf78b8f718f56e70000db229a3c94310b95de153fddfbc'),
    ('0025_fix_customer_role', 'ff3f99f8fd5bc1e9c75a389366351814ea99d017b2d069048c98d02e9aebcb0b'),
    ('0026_v2_core_settings_scheduler_api', '87ea8b3ddf569ef183b65278f26108de90ecdae326e0bae0325394bde2ca086c'),
    ('0027_user_lifecycle', '2a9101b7e3a08592aca626c3c451efc1f09f134160d1ccfeedea08357c4b5a99'),
    ('0028_userlife_unfreeze_job', '404905b8cb05e4d6ab324ecb60ce55deb9d72798ce10ab25d0c75720e06cc9fd'),
    ('0029_permission_code_view_and_module_contrib', '67c298caa13ae588c6a5070b19b170f27e8cf29dd0c785e5bb6324e311a5b2aa'),
    ('0030_openapi_key_owner', 'e5b7d6901947e57ec9fed5420ed955e0be4ea13e833ea6e6fdd40bd74e07a06a'),
    ('0031_scheduler_job_delete_permission', 'b95163afd22f75b299cd76ba288e7c33256824aa1a9fb048fb2af8016d2a88a3'),
    ('0032_resource_schedule', 'c007aba976648c12ff71acd26a2b4fe295fff01ee2ccf04ce90a7dc6eff11249'),
    ('0033_task_approve_permission', '410502d27348bdd3e03468172d2a8f05e9e7153754dbf3f8d054019ddef0a444'),
    ('0034_telegram_notify', '9f6287f0818eae59ae45acc5e66fce11369e5ea105f14794cbfdabbffd96c90c'),
    ('0035_login_lock_admin', '8fbbeb38126123e63c2f628f6f58fbea26c651501c4e025b31279e788fe0cfcd'),
    ('0036_login_ip_locks', '9d9c113a0ae81067c2f75ccca1414cbe31e5699ef2297e6bac4f6ad95f44f6fa'),
    ('0037_user_presence_and_deletion', 'a82656c1838564c4ed0704526c3255406399bae57c3e05c5d0a56b4476c945be')
ON CONFLICT (version) DO NOTHING;

COMMIT;
