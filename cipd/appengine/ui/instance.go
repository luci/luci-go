// Copyright 2018 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package ui

import (
	"fmt"
	"strings"

	"github.com/dustin/go-humanize"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/templates"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/common"
)

func instancePage(c *router.Context, pkg, ver string) error {
	pkg = strings.Trim(pkg, "/")
	if err := common.ValidatePackageName(pkg); err != nil {
		return status.Errorf(codes.InvalidArgument, "%s", err)
	}
	if err := common.ValidateInstanceVersion(ver); err != nil {
		return status.Errorf(codes.InvalidArgument, "%s", err)
	}

	ctx := c.Request.Context()
	svc := state(ctx).services

	var objRef *caspb.ObjectRef
	if common.ValidateInstanceID(ver, common.KnownHash) == nil {
		objRef = common.InstanceIDToObjectRef(ver)
	} else {
		resolved, err := svc.PublicRepo.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: pkg,
			Version: ver,
		})
		if err != nil {
			return err
		}
		objRef = resolved.Instance
	}

	desc, err := svc.PublicRepo.DescribeInstance(ctx, &repopb.DescribeInstanceRequest{
		Package:                pkg,
		Instance:               objRef,
		DescribeRefs:           true,
		DescribeTags:           true,
		DescribeMetadata:       true,
		OmitUnpermittedDetails: true,
	})
	if err != nil {
		return err
	}

	name := ""
	chunks := strings.Split(pkg, "/")
	if len(chunks) > 1 {
		name = fmt.Sprintf("%s-%s", chunks[len(chunks)-2], chunks[len(chunks)-1])
	} else {
		name = chunks[0]
	}
	url, err := svc.PublicRepo.GetSignedURL(ctx, desc.Instance, name+".zip")
	if err != nil {
		return err
	}

	inst := desc.Instance
	now := clock.Now(ctx).UTC()
	age := ""
	if inst.RegisteredTs != nil {
		age = humanize.RelTime(inst.RegisteredTs.AsTime(), now, "", "")
	}
	templates.MustRender(ctx, c.Writer, "pages/instance.html", map[string]any{
		"Package":     pkg,
		"Version":     ver,
		"InstanceID":  common.ObjectRefToInstanceID(inst.Instance),
		"Breadcrumbs": breadcrumbs(pkg, ver, true),
		"HashAlgo":    inst.Instance.HashAlgo.String(),
		"HexDigest":   inst.Instance.HexDigest,
		"DownloadURL": url.SignedUrl,
		"OmittedInfo": desc.GetOmitted().GetInfo(),
		"Uploader":    strings.TrimPrefix(inst.RegisteredBy, "user:"),
		"Age":         age,
		"Refs": refsBlock{
			Items:   refsListing(desc.Refs, pkg, now),
			Omitted: desc.GetOmitted().GetRefs(),
		},
		"Tags": tagsBlock{
			Items:   tagsListing(desc.Tags, pkg, now),
			Omitted: desc.GetOmitted().GetTags(),
		},
		"OmittedMetadata": desc.GetOmitted().GetMetadata(),
		"Metadata":        instanceMetadataListing(desc.Metadata, now),
	})
	return nil
}
