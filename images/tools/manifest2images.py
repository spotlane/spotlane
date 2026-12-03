#!/usr/bin/env python3
import argparse
import json
import re
import sys

CLOUDS = {"amazon-ebs": "aws", "googlecompute": "gcp", "azure-arm": "azure"}
AMI = re.compile(r"^[a-z]{2}(-[a-z]+)+-\d+:ami-[0-9a-f]+$")


def refs_for(build, args):
    cloud = CLOUDS.get(build.get("builder_type", ""))
    data = build.get("custom_data") or {}
    artifact = build.get("artifact_id", "")
    if cloud == "aws":
        out = {}
        for part in filter(None, artifact.split(",")):
            if not AMI.match(part):
                raise ValueError(f"unexpected amazon-ebs artifact_id part {part!r}")
            region, ami = part.split(":", 1)
            out[f"aws/{region}"] = ami
        return out
    if cloud == "gcp":
        project = data.get("gcp_project", "")
        if not project or not artifact:
            raise ValueError("googlecompute build needs artifact_id and custom_data.gcp_project")
        if args.gcp_family:
            return {"gcp": f"projects/{project}/global/images/family/spotlane-{data['image']}"}
        return {"gcp": f"projects/{project}/global/images/{artifact}"}
    if cloud == "azure":
        image, version = data.get("azure_image", ""), data.get("azure_image_version", "")
        if not image or not version:
            raise ValueError("azure-arm build needs custom_data.azure_image and azure_image_version")
        if args.azure_community_gallery:
            return {"azure": f"/communityGalleries/{args.azure_community_gallery}/images/{image}/versions/{version}"}
        if args.azure_shared_gallery:
            return {"azure": f"/sharedGalleries/{args.azure_shared_gallery}/images/{image}/versions/{version}"}
        sub, rg, gallery = data.get("azure_subscription", ""), data.get("azure_resource_group", ""), data.get("azure_gallery", "")
        if not sub or not rg or not gallery:
            raise ValueError("azure-arm build needs azure_subscription, azure_resource_group and azure_gallery")
        return {
            "azure": f"/subscriptions/{sub}/resourceGroups/{rg}/providers/Microsoft.Compute"
            f"/galleries/{gallery}/images/{image}/versions/{version}"
        }
    raise ValueError(f"unsupported builder_type {build.get('builder_type')!r}")


def collect(manifest, args):
    builds = manifest.get("builds") or []
    if args.last_run:
        builds = [b for b in builds if b.get("packer_run_uuid") == manifest.get("last_run_uuid")]
    latest = {}
    for b in sorted(builds, key=lambda b: b.get("build_time", 0)):
        image = (b.get("custom_data") or {}).get("image")
        if not image:
            raise ValueError("build without custom_data.image")
        latest[(image, CLOUDS.get(b.get("builder_type", ""), ""))] = b
    images = {}
    for (image, _), b in latest.items():
        images.setdefault(image, {}).update(refs_for(b, args))
    return {name: dict(sorted(refs.items())) for name, refs in sorted(images.items())}


def to_yaml(images):
    lines = ["images:"]
    for name, refs in images.items():
        lines.append(f"  {name}:")
        for key, ref in refs.items():
            lines.append(f"    {json.dumps(key)}: {json.dumps(ref)}")
    return "\n".join(lines) + "\n"


def main():
    p = argparse.ArgumentParser(description="Turn a Packer manifest into the images: map of server.yaml.")
    p.add_argument("manifest", nargs="+", help="Packer manifest.json files, merged in order")
    p.add_argument("--last-run", action="store_true", help="only builds of each manifest's last packer run")
    p.add_argument("--gcp-family", action="store_true", help="reference the GCP image family instead of the image")
    g = p.add_mutually_exclusive_group()
    g.add_argument("--azure-community-gallery", metavar="PUBLIC_NAME")
    g.add_argument("--azure-shared-gallery", metavar="UNIQUE_NAME")
    p.add_argument("--json", action="store_true", help="print JSON instead of YAML")
    args = p.parse_args()

    merged = {}
    try:
        for path in args.manifest:
            with open(path, encoding="utf-8") as f:
                for name, refs in collect(json.load(f), args).items():
                    merged.setdefault(name, {}).update(refs)
    except (OSError, ValueError) as e:
        print(f"manifest2images: {e}", file=sys.stderr)
        return 1
    merged = {name: dict(sorted(refs.items())) for name, refs in sorted(merged.items())}
    sys.stdout.write(json.dumps({"images": merged}, indent=2) + "\n" if args.json else to_yaml(merged))
    return 0


if __name__ == "__main__":
    sys.exit(main())
