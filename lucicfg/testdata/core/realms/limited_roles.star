luci.project(
    name = "proj",
    buildbucket = "cr-buildbucket-dev.appspot.com",
    scheduler = "luci-scheduler-dev.appspot.com",
)

luci.bucket(
    name = "bucket",
    acls = [
        acl.entry(
            roles = [
                acl.BUILDBUCKET_LIMITED_TRIGGERER,
                acl.SCHEDULER_LIMITED_TRIGGERER,
            ],
            groups = "limited-triggerers",
            users = "limited@example.com",
        ),
        acl.entry(
            roles = acl.SCHEDULER_OPERATOR,
            groups = "operators",
        ),
    ],
)

# Expect configs:
#
# === cr-buildbucket-dev.cfg
# buckets {
#   name: "bucket"
# }
# ===
#
# === project.cfg
# name: "proj"
# ===
#
# === realms.cfg
# realms {
#   name: "@root"
# }
# realms {
#   name: "bucket"
#   bindings {
#     role: "role/buildbucket.limitedTriggerer"
#     principals: "group:limited-triggerers"
#     principals: "user:limited@example.com"
#   }
#   bindings {
#     role: "role/scheduler.limitedTriggerer"
#     principals: "group:limited-triggerers"
#     principals: "user:limited@example.com"
#   }
#   bindings {
#     role: "role/scheduler.operator"
#     principals: "group:operators"
#   }
# }
# ===
