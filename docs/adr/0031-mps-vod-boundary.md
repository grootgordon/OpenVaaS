# 0031 MPS 与 VOD 的服务边界

状态：Accepted
日期：2026-12-23

## 背景

业务方既可独立使用 MPS，也可通过 VOD 管理上传、转码和播放。若 VOD 直接读取 MPS 作业表，数据库变更就需要两套服务同时升级。

## 决定

MPS 管理处理任务和工作流。VOD 通过签名 OpenAPI 提交和查询任务，验证回调并定期对账。即使部署在同一进程或共用一个 MySQL 实例，也由各自的服务维护业务表。

## 影响

VOD 需要处理回调重复或丢失。MPS 保持 VOD 依赖的字段兼容。对应[需求 R-01、R-03、R-04](../requirements/README.md)，由[冻结契约测试](../../internal/mps/frozen_test.go)和[端到端测试](../../internal/e2e/e2e_test.go)验证。
