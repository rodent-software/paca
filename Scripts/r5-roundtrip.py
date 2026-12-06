#!/usr/bin/env python3
"""R5 integration: push an assembled image to a local authenticated registry,
then pull it into a fresh home by digest and verify the result.

--chunked forces the chunked upload fallback, --real runs against ttl.sh, and
--target <ref> validates push/pull against any registry (for example a private
one) using credentials from flags, environment or the Docker config.

The image is a small synthetic tart-format image built from real components of
the ubuntu-24.04 image in the local store (one disk chunk), so the round trip is
fast while still exercising the real manifest/blob path.
"""
import fcntl
import hashlib
import importlib.util
import json
import os
import shutil
import subprocess
import sys
import tempfile
import uuid

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PACA = os.path.join(ROOT, ".build/paca-go")
REGISTRY_SCRIPT = os.path.join(ROOT, "Scripts/test-registry.py")
USERNAME, PASSWORD = "paca", "secret"


def load_registry():
    spec = importlib.util.spec_from_file_location("test_registry", REGISTRY_SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def run(*args, env=None, expect=0):
    result = subprocess.run(
        list(args), capture_output=True, text=True,
        env={**os.environ, **(env or {})})
    if expect is not None and result.returncode != expect:
        sys.exit(f"FAIL: {' '.join(args)}\nrc={result.returncode}\n"
                 f"{result.stdout}\n{result.stderr}")
    return result


def argument_value(name):
    if name not in sys.argv:
        return None
    index = sys.argv.index(name)
    if index + 1 >= len(sys.argv):
        sys.exit(f"{name} needs a value")
    return sys.argv[index + 1]


def repository_of(reference):
    """Drops a tag or digest from a reference, keeping a registry port."""
    reference = reference.split("@", 1)[0]
    colon = reference.rfind(":")
    slash = reference.rfind("/")
    return reference[:colon] if colon > slash else reference


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def main():
    real = "--real" in sys.argv
    chunked = "--chunked" in sys.argv
    if not os.path.exists(PACA):
        sys.exit("build first: ./Scripts/build-agents.sh")
    target = argument_value("--target")
    credentials = []
    if argument_value("--username"):
        credentials += ["--username", argument_value("--username")]
    if argument_value("--password"):
        credentials += ["--password", argument_value("--password")]
    ubuntu = os.path.expanduser("~/.paca/vms/ubuntu-24.04")
    store = os.path.expanduser("~/.paca/store/blobs/sha256")
    if not os.path.exists(os.path.join(ubuntu, "manifest.json")):
        sys.exit("ubuntu-24.04 image is required for the fixture")

    manifest = json.load(open(os.path.join(ubuntu, "manifest.json")))
    config_layer = manifest["layers"][0]
    config_bytes = open(os.path.join(ubuntu, "config.json"), "rb").read()
    assert digest(config_bytes) == config_layer["digest"], (
        "assembled config.json is not the tart config layer")
    nvram_layer = next(l for l in manifest["layers"] if "nvram" in l["mediaType"])
    nvram_bytes = open(os.path.join(ubuntu, "nvram.bin"), "rb").read()
    assert digest(nvram_bytes) == nvram_layer["digest"]

    chunks = []
    for layer in manifest["layers"]:
        if "disk.v2" not in layer["mediaType"]:
            continue
        path = os.path.join(store, layer["digest"].split(":")[1])
        if os.path.exists(path):
            chunks.append((os.path.getsize(path), layer, path))
    chunks.sort()
    _, chunk_layer, chunk_path = chunks[0]
    chunk_bytes = open(chunk_path, "rb").read()
    assert digest(chunk_bytes) == chunk_layer["digest"]
    uncompressed_size = int(chunk_layer["annotations"]["org.cirruslabs.tart.uncompressed-size"])
    uncompressed_digest = chunk_layer["annotations"]["org.cirruslabs.tart.uncompressed-content-digest"]

    oci_config = json.dumps({
        "architecture": "arm64", "os": "darwin",
        "rootfs": {"type": "layers", "diff_ids": []}, "config": {},
    }, separators=(",", ":")).encode()
    tiny_manifest = {
        "schemaVersion": 2,
        "mediaType": "application/vnd.oci.image.manifest.v1+json",
        "config": {
            "mediaType": "application/vnd.oci.image.config.v1+json",
            "digest": digest(oci_config), "size": len(oci_config),
        },
        "layers": [
            {"mediaType": config_layer["mediaType"],
             "digest": config_layer["digest"], "size": config_layer["size"]},
            {"mediaType": chunk_layer["mediaType"],
             "digest": chunk_layer["digest"], "size": len(chunk_bytes),
             "annotations": chunk_layer["annotations"]},
            {"mediaType": nvram_layer["mediaType"],
             "digest": digest(nvram_bytes), "size": len(nvram_bytes)},
        ],
    }
    manifest_bytes = json.dumps(tiny_manifest, separators=(",", ":")).encode()
    manifest_digest = digest(manifest_bytes)

    push_home = tempfile.mkdtemp(prefix="paca-r5-push-")
    pull_home = tempfile.mkdtemp(prefix="paca-r5-pull-")
    registry_dir = tempfile.mkdtemp(prefix="paca-r5-registry-")
    try:
        # Seed an isolated store + assembled image directory.
        blob_dir = os.path.join(push_home, "store/blobs/sha256")
        os.makedirs(blob_dir)
        with open(os.path.join(push_home, "store/oci-layout"), "w") as handle:
            handle.write('{"imageLayoutVersion":"1.0.0"}')
        for data in (config_bytes, chunk_bytes, nvram_bytes, oci_config):
            with open(os.path.join(blob_dir, digest(data).split(":")[1]), "wb") as handle:
                handle.write(data)
        image_dir = os.path.join(push_home, "vms/tiny")
        os.makedirs(image_dir)
        with open(os.path.join(image_dir, "manifest.json"), "wb") as handle:
            handle.write(manifest_bytes)
        with open(os.path.join(image_dir, "source.json"), "w") as handle:
            json.dump({
                "name": "tiny",
                "reference": "localhost/test/tiny:r5",
                "digest": manifest_digest,
                "directory": image_dir,
                "assembledAt": "2026-12-05T00:00:00Z",
                "uncompressedDiskBytes": uncompressed_size,
                "chunkCount": 1,
                "nvramBytes": len(nvram_bytes),
            }, handle)
        with open(os.path.join(image_dir, "config.json"), "wb") as handle:
            handle.write(config_bytes)

        registry = load_registry().RegistryServer(
            registry_dir, USERNAME, PASSWORD,
            reject_monolithic=chunked).start()
        push_env = {"PACA_UPLOAD_CHUNK_SIZE": "16384"} if chunked else None
        base = f"127.0.0.1:{registry.port}/test/tiny"
        try:
            print(f"registry  127.0.0.1:{registry.port}")
            print("push      tiny")
            result = run(
                PACA, "image", "push", "tiny", "--to", f"{base}:r5",
                "--home", push_home, "--username", USERNAME, "--password", PASSWORD,
                env=push_env)
            assert manifest_digest in result.stdout, result.stdout
            assert str(registry.port) in result.stdout
            if chunked:
                patches = registry.httpd.registry.patch_count
                assert patches > 0, "chunked fallback sent no PATCH requests"
                print(f"chunked   {patches} PATCH requests")

            print("inspect   remote manifest")
            inspected = run(
                PACA, "image", "inspect", f"{base}:r5", "--remote",
                "--username", USERNAME, "--password", PASSWORD).stdout
            assert manifest_digest in inspected, inspected

            print("push      pinned by digest")
            run(
                PACA, "image", "push", "tiny", "--to", f"{base}@{manifest_digest}",
                "--home", push_home, "--username", USERNAME, "--password", PASSWORD)

            print("pull      by digest into a fresh home")
            run(
                PACA, "image", "pull", f"{base}@{manifest_digest}",
                "--home", pull_home, "--name", "pulled",
                "--username", USERNAME, "--password", PASSWORD)
            pulled = os.path.join(pull_home, "vms/pulled")
            source = json.load(open(os.path.join(pulled, "source.json")))
            assert source["digest"] == manifest_digest, source
            assert open(os.path.join(pulled, "manifest.json"), "rb").read() == manifest_bytes
            assert open(os.path.join(pulled, "config.json"), "rb").read() == config_bytes
            assert open(os.path.join(pulled, "nvram.bin"), "rb").read() == nvram_bytes
            disk = os.path.join(pulled, "disk.img")
            assert os.path.getsize(disk) == uncompressed_size
            disk_hash = "sha256:" + hashlib.sha256(open(disk, "rb").read()).hexdigest()
            assert disk_hash == uncompressed_digest, (disk_hash, uncompressed_digest)
            print(f"verified  manifest {manifest_digest[:19]}…, disk {uncompressed_size} bytes")

            print("pull      with a wrong digest is rejected")
            bad = run(
                PACA, "image", "pull", f"{base}@sha256:{'0' * 64}",
                "--home", pull_home, "--name", "bad",
                "--username", USERNAME, "--password", PASSWORD, expect=1)
            assert "404" in bad.stderr or "digest" in bad.stderr.lower(), bad.stderr

            print("push      with a bad password is rejected")
            bad = run(
                PACA, "image", "push", "tiny", "--to", f"{base}:nope",
                "--home", push_home, "--username", USERNAME, "--password", "wrong",
                expect=1)
            assert "authentication" in bad.stderr.lower() or "401" in bad.stderr, bad.stderr

            print("pull      refuses a name another process is assembling")
            lock_path = os.path.join(pull_home, "vms/.locked.lock")
            os.makedirs(os.path.dirname(lock_path), exist_ok=True)
            with open(lock_path, "w") as handle:
                fcntl.flock(handle, fcntl.LOCK_EX)
                locked = run(
                    PACA, "image", "pull", f"{base}@{manifest_digest}",
                    "--home", pull_home, "--name", "locked",
                    "--username", USERNAME, "--password", PASSWORD, expect=1)
                assert "lock" in locked.stderr.lower(), locked.stderr
            if target:
                print(f"push/pull against configured registry ({target})")
                target_home = tempfile.mkdtemp(prefix="paca-r5-target-")
                try:
                    out = run(
                        PACA, "image", "push", "tiny", "--to", target,
                        "--home", push_home, *credentials).stdout
                    assert manifest_digest in out, out
                    pinned = f"{repository_of(target)}@{manifest_digest}"
                    run(
                        PACA, "image", "pull", pinned, "--home", target_home,
                        "--name", "target", *credentials)
                    directory = os.path.join(target_home, "vms/target")
                    assert open(os.path.join(directory, "manifest.json"), "rb").read() == manifest_bytes
                    assert open(os.path.join(directory, "nvram.bin"), "rb").read() == nvram_bytes
                    assert os.path.getsize(os.path.join(directory, "disk.img")) == uncompressed_size
                    print(f"target    {pinned[:60]}…")
                finally:
                    shutil.rmtree(target_home, ignore_errors=True)
            if real:
                print("push/pull against a real public registry (ttl.sh)")
                tag = "paca-r5-" + uuid.uuid4().hex[:10]
                target = f"ttl.sh/{tag}:1h"
                real_home = tempfile.mkdtemp(prefix="paca-r5-real-")
                try:
                    out = run(
                        PACA, "image", "push", "tiny", "--to", target,
                        "--home", push_home).stdout
                    assert manifest_digest in out, out
                    run(
                        PACA, "image", "pull", f"ttl.sh/{tag}@{manifest_digest}",
                        "--home", real_home, "--name", "real")
                    directory = os.path.join(real_home, "vms/real")
                    source = json.load(open(os.path.join(directory, "source.json")))
                    assert source["digest"] == manifest_digest, source
                    assert os.path.getsize(os.path.join(directory, "disk.img")) == uncompressed_size
                    assert open(os.path.join(directory, "nvram.bin"), "rb").read() == nvram_bytes
                    print(f"real      ttl.sh/{tag} -> {manifest_digest[:19]}…")
                finally:
                    shutil.rmtree(real_home, ignore_errors=True)
            print("PASS")
        finally:
            registry.stop()
    finally:
        for path in (push_home, pull_home, registry_dir):
            shutil.rmtree(path, ignore_errors=True)


if __name__ == "__main__":
    main()
