# Copyright 2023 The LUCI Authors. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.
#
# Upstream envoyproxy/envoy:distroless-* is only rebuilt on Envoy releases, so
# its Debian glibc lags security updates. Copy /usr/local/bin/envoy onto the
# Debian 13 distroless nonroot base (auto-rolled via infra/build/images/pins.yaml).
FROM envoyproxy/envoy:distroless-v1.39.6 AS envoy

FROM gcr.io/distroless/base-nossl-debian13:nonroot

COPY --from=envoy /usr/local/bin/envoy /usr/local/bin/envoy

WORKDIR /app

COPY ./envoy.yaml .

# Validate the envoy configuration file (exec form; distroless has no /bin/sh).
RUN ["/usr/local/bin/envoy", "--mode", "validate", "-c", "./envoy.yaml"]

ENTRYPOINT ["/usr/local/bin/envoy", "-c", "./envoy.yaml"]
