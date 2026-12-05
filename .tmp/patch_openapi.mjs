import { readFile, writeFile } from "node:fs/promises";

const path = new URL("../docs/api/openapi.json", import.meta.url);
const spec = JSON.parse(await readFile(path, "utf8"));

const listQuery = [
  {
    name: "limit",
    in: "query",
    required: false,
    description: "单页条数，默认 50。",
    schema: { type: "integer", minimum: 1, maximum: 500 }
  },
  {
    name: "cursor",
    in: "query",
    required: false,
    description: "键集分页游标，取上一页 next_cursor；留空表示首页。",
    schema: { type: "string" }
  }
];

const bearer = [{ bearerAuth: [] }];
const readResponses = {
  "400": { $ref: "#/components/responses/BadRequest" },
  "401": { $ref: "#/components/responses/Unauthorized" },
  "403": { $ref: "#/components/responses/Forbidden" },
  "500": { $ref: "#/components/responses/InternalError" },
  "503": { $ref: "#/components/responses/ServiceUnavailable" }
};

function listGet({ tags, operationId, summary, schema, extraParams = [], extraErrors = [] }) {
  return {
    tags,
    operationId,
    summary,
    security: bearer,
    parameters: [...listQuery, ...extraParams],
    responses: {
      "200": {
        description: summary,
        headers: {
          "X-Request-Id": { $ref: "#/components/headers/X-Request-Id" },
          "Cache-Control": { $ref: "#/components/headers/Cache-Control" }
        },
        content: {
          "application/json": {
            schema: { $ref: `#/components/schemas/${schema}` }
          }
        }
      },
      ...readResponses
    },
    "x-error-codes": [
      "invalid_request",
      "unauthorized",
      "forbidden",
      "server_busy",
      "internal_error",
      ...extraErrors
    ]
  };
}

spec.paths["/api/v1/users"].get = listGet({
  tags: ["用户"],
  operationId: "listUsers",
  summary: "列出当前租户用户摘要",
  schema: "UserListResponse",
  extraParams: [
    {
      name: "q",
      in: "query",
      required: false,
      description: "用户名子串过滤，大小写不敏感。",
      schema: { type: "string", maxLength: 128 }
    }
  ]
});

spec.paths["/api/v1/authz/roles"].get = listGet({
  tags: ["授权"],
  operationId: "listRoles",
  summary: "列出当前租户的角色绑定",
  schema: "RoleListResponse"
});
// list roles has no limit/cursor in handler - still OK to document optional unused or keep simple
spec.paths["/api/v1/authz/roles"].get.parameters = [];

spec.paths["/api/v1/authz/permissions"].get = listGet({
  tags: ["授权"],
  operationId: "listPermissions",
  summary: "列出当前租户的权限策略",
  schema: "PermissionListResponse"
});
spec.paths["/api/v1/authz/permissions"].get.parameters = [];

spec.paths["/api/v1/auth/register"] = {
  post: {
    tags: ["认证"],
    operationId: "register",
    summary: "提交公开注册申请",
    description: "公开接口，仅落库为 pending，不直接创建账号。用户名已占用与待审冲突统一返回 registration_unavailable，避免用户枚举。叠加登录限流。",
    security: [],
    requestBody: {
      required: true,
      content: {
        "application/json": {
          schema: { $ref: "#/components/schemas/RegisterRequest" }
        }
      }
    },
    responses: {
      "202": {
        description: "申请已提交",
        headers: {
          "X-Request-Id": { $ref: "#/components/headers/X-Request-Id" },
          "Cache-Control": { $ref: "#/components/headers/Cache-Control" }
        },
        content: {
          "application/json": {
            schema: { $ref: "#/components/schemas/RegisterResponse" }
          }
        }
      },
      "400": { $ref: "#/components/responses/BadRequest" },
      "409": { $ref: "#/components/responses/Conflict" },
      "429": { $ref: "#/components/responses/TooManyRequests" },
      "500": { $ref: "#/components/responses/InternalError" },
      "503": { $ref: "#/components/responses/ServiceUnavailable" }
    },
    "x-error-codes": [
      "invalid_request",
      "registration_unavailable",
      "tenant_unavailable",
      "too_many_requests",
      "rate_limiter_unavailable",
      "server_busy",
      "internal_error"
    ]
  }
};

spec.paths["/api/v1/registrations"] = {
  get: listGet({
    tags: ["注册审批"],
    operationId: "listRegistrations",
    summary: "分页列出当前租户的注册申请",
    schema: "RegistrationListResponse",
    extraParams: [
      {
        name: "status",
        in: "query",
        required: false,
        schema: {
          type: "string",
          enum: ["pending", "approved", "rejected"]
        }
      }
    ]
  })
};

spec.paths["/api/v1/registrations/{id}/approve"] = {
  post: {
    tags: ["注册审批"],
    operationId: "approveRegistration",
    summary: "审批通过注册申请并创建账号",
    description: "需要 Bearer 与 registrations 写权限。默认绑定 member；角色绑定失败时禁用新账号并返回 500。",
    security: bearer,
    parameters: [
      { $ref: "#/components/parameters/IdempotencyKey" },
      {
        name: "id",
        in: "path",
        required: true,
        schema: { type: "string", format: "uuid" }
      }
    ],
    requestBody: {
      required: false,
      content: {
        "application/json": {
          schema: { $ref: "#/components/schemas/ApproveRegistrationRequest" }
        }
      }
    },
    responses: {
      "201": {
        description: "审批通过并创建用户",
        headers: {
          "X-Request-Id": { $ref: "#/components/headers/X-Request-Id" },
          "Cache-Control": { $ref: "#/components/headers/Cache-Control" },
          "Idempotency-Replayed": { $ref: "#/components/headers/Idempotency-Replayed" }
        },
        content: {
          "application/json": {
            schema: { $ref: "#/components/schemas/ApproveRegistrationResponse" }
          }
        }
      },
      "400": { $ref: "#/components/responses/BadRequest" },
      "401": { $ref: "#/components/responses/Unauthorized" },
      "403": { $ref: "#/components/responses/Forbidden" },
      "404": { $ref: "#/components/responses/NotFound" },
      "409": { $ref: "#/components/responses/Conflict" },
      "413": { $ref: "#/components/responses/PayloadTooLarge" },
      "500": { $ref: "#/components/responses/InternalError" },
      "503": { $ref: "#/components/responses/ServiceUnavailable" }
    },
    "x-error-codes": [
      "invalid_request",
      "invalid_idempotency_key",
      "unauthorized",
      "forbidden",
      "not_found",
      "registration_not_pending",
      "username_exists",
      "idempotency_key_reused",
      "idempotency_in_progress",
      "payload_too_large",
      "server_busy",
      "internal_error"
    ]
  }
};

spec.paths["/api/v1/registrations/{id}/reject"] = {
  post: {
    tags: ["注册审批"],
    operationId: "rejectRegistration",
    summary: "驳回注册申请",
    security: bearer,
    parameters: [
      { $ref: "#/components/parameters/IdempotencyKey" },
      {
        name: "id",
        in: "path",
        required: true,
        schema: { type: "string", format: "uuid" }
      }
    ],
    requestBody: {
      required: false,
      content: {
        "application/json": {
          schema: { $ref: "#/components/schemas/RejectRegistrationRequest" }
        }
      }
    },
    responses: {
      "204": { $ref: "#/components/responses/NoContent" },
      "400": { $ref: "#/components/responses/BadRequest" },
      "401": { $ref: "#/components/responses/Unauthorized" },
      "403": { $ref: "#/components/responses/Forbidden" },
      "409": { $ref: "#/components/responses/Conflict" },
      "413": { $ref: "#/components/responses/PayloadTooLarge" },
      "500": { $ref: "#/components/responses/InternalError" },
      "503": { $ref: "#/components/responses/ServiceUnavailable" }
    },
    "x-error-codes": [
      "invalid_request",
      "invalid_idempotency_key",
      "unauthorized",
      "forbidden",
      "registration_not_pending",
      "idempotency_key_reused",
      "idempotency_in_progress",
      "payload_too_large",
      "server_busy",
      "internal_error"
    ]
  }
};

Object.assign(spec.components.schemas, {
  UserListResponse: {
    type: "object",
    required: ["items", "limit", "next_cursor"],
    additionalProperties: false,
    properties: {
      items: {
        type: "array",
        items: {
          type: "object",
          required: ["id", "username", "status", "created_at"],
          additionalProperties: false,
          properties: {
            id: { type: "string", format: "uuid" },
            username: { type: "string" },
            status: { type: "string" },
            created_at: { type: "string", format: "date-time" }
          }
        }
      },
      limit: { type: "integer" },
      next_cursor: { type: "string" }
    }
  },
  RoleListResponse: {
    type: "object",
    required: ["items"],
    additionalProperties: false,
    properties: {
      items: {
        type: "array",
        items: {
          type: "object",
          required: ["user_id", "username", "role"],
          additionalProperties: false,
          properties: {
            user_id: { type: "string", format: "uuid" },
            username: { type: "string" },
            role: { type: "string" }
          }
        }
      }
    }
  },
  PermissionListResponse: {
    type: "object",
    required: ["items"],
    additionalProperties: false,
    properties: {
      items: {
        type: "array",
        items: {
          type: "object",
          required: ["role", "object", "action"],
          additionalProperties: false,
          properties: {
            role: { type: "string" },
            object: { type: "string" },
            action: { type: "string" }
          }
        }
      }
    }
  },
  RegisterRequest: {
    type: "object",
    required: ["username", "password"],
    additionalProperties: false,
    properties: {
      username: { type: "string", minLength: 3, maxLength: 128 },
      email: { type: "string", maxLength: 254 },
      password: { type: "string", minLength: 8, maxLength: 1024, writeOnly: true },
      tenant_slug: { type: "string", maxLength: 64 }
    }
  },
  RegisterResponse: {
    type: "object",
    required: ["status", "message"],
    additionalProperties: false,
    properties: {
      status: { type: "string", enum: ["pending"] },
      message: { type: "string" }
    }
  },
  RegistrationListResponse: {
    type: "object",
    required: ["items", "limit", "next_cursor"],
    additionalProperties: false,
    properties: {
      items: {
        type: "array",
        items: {
          type: "object",
          required: ["id", "username", "email", "status", "submitted_at"],
          additionalProperties: false,
          properties: {
            id: { type: "string", format: "uuid" },
            username: { type: "string" },
            email: { type: "string" },
            status: { type: "string" },
            submitted_at: { type: "string", format: "date-time" },
            submitted_ip: { type: "string" },
            user_agent: { type: "string" },
            reviewed_by: { type: "string" },
            reviewer_name: { type: "string" },
            reviewed_at: { type: "string", format: "date-time" },
            review_note: { type: "string" }
          }
        }
      },
      limit: { type: "integer" },
      next_cursor: { type: "string" }
    }
  },
  ApproveRegistrationRequest: {
    type: "object",
    additionalProperties: false,
    properties: {
      role: { type: "string", enum: ["member", "viewer"] }
    }
  },
  ApproveRegistrationResponse: {
    type: "object",
    required: ["user_id", "username", "status", "role"],
    additionalProperties: false,
    properties: {
      user_id: { type: "string", format: "uuid" },
      username: { type: "string" },
      status: { type: "string", enum: ["active"] },
      role: { type: "string" }
    }
  },
  RejectRegistrationRequest: {
    type: "object",
    additionalProperties: false,
    properties: {
      note: { type: "string", maxLength: 200 }
    }
  }
});

if (!spec.components.responses.NotFound) {
  spec.components.responses.NotFound = {
    description: "资源不存在",
    headers: {
      "X-Request-Id": { $ref: "#/components/headers/X-Request-Id" },
      "Cache-Control": { $ref: "#/components/headers/Cache-Control" }
    },
    content: {
      "application/json": {
        schema: { $ref: "#/components/schemas/ErrorResponse" }
      }
    }
  };
}

await writeFile(path, JSON.stringify(spec, null, 2) + "\n");
console.log("patched openapi.json");
