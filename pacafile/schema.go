package pacafile

// Schema returns a JSON Schema for the current Pacafile format. Editors can
// use it for completion and validation.
func Schema() string {
	return pacafileSchema
}

const pacafileSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "https://paca.dev/schemas/pacafile-v1alpha3.json",
  "title": "Pacafile",
  "description": "One self-contained Paca image definition. Every image is built from bootstrap media on the host; where the image is published is an invocation argument, not part of the file.",
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "bootstrap"],
  "properties": {
    "version": {"type": "string", "const": "v1alpha3"},
    "name": {"type": "string", "description": "Image name; also the default local target name."},
    "bootstrap": {
      "oneOf": [
        {"type": "string", "description": "Built-in catalog source such as ubuntu-24.04.5-amd64, macos-27.3.1-arm64 or windows-11-enterprise-eval-amd64. The source supplies platform and media defaults."},
        {"$ref": "#/$defs/bootstrap"}
      ]
    },
    "platform": {
      "oneOf": [
        {"type": "string", "description": "Guest platform as os or os/arch, for example linux/amd64."},
        {
          "type": "object",
          "additionalProperties": false,
          "description": "Optional. Inferred from a catalog bootstrap, otherwise defaults to the host platform.",
          "properties": {
            "os": {"type": "string", "description": "Guest OS. Aliases are canonicalized.", "enum": ["linux", "macos", "darwin", "mac", "osx", "windows", "win"]},
            "arch": {"type": "string", "description": "Guest architecture. Aliases are canonicalized.", "enum": ["amd64", "x86_64", "x86-64", "x64", "arm64", "aarch64", "arm64v8"]}
          }
        }
      ]
    },
    "resources": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "cpu": {"type": "integer", "minimum": 1},
        "memory": {
          "oneOf": [
            {"type": "string", "description": "For example 8GiB or 512M."},
            {"type": "integer", "minimum": 1, "description": "MiB when there is no unit."}
          ]
        },
        "disk": {
          "oneOf": [
            {"type": "string", "description": "Writable disk capacity, for example 64GiB. Disk-backed macOS/Windows images use it for their root disk; Linux uses it for the per-run scratch/overlay disk. Defaults from the catalog or platform (8GiB on Linux, 64GiB on macOS/Windows)."},
            {"type": "integer", "minimum": 1, "description": "MiB when there is no unit."}
          ]
        }
      }
    },
    "context": {
      "oneOf": [
        {"type": "string", "description": "Build context directory; shorthand for {dir: ...}."},
        {"type": "object", "additionalProperties": false, "properties": {"dir": {"type": "string"}}}
      ]
    },
    "build": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "workdir": {"type": "string"},
        "user": {"type": "string"},
        "shell": {"type": "string"},
        "network": {"type": "string", "enum": ["none", "nat"]},
        "vtpm": {"type": "boolean", "description": "Windows guests only: boot with an HCS vTPM and Secure Boot (cache: true steps are disabled)."},
        "timeout": {"type": "string", "description": "For example 10m or 1h30m."},
        "env": {"type": "object", "additionalProperties": {"type": "string"}},
        "secrets": {"$ref": "#/$defs/mounts"},
        "caches": {"$ref": "#/$defs/mounts"},
        "steps": {
          "type": "array",
          "items": {"$ref": "#/$defs/step"},
          "description": "Optional build steps. A bootstrap-only image can omit build entirely."
        }
      }
    },
    "image": {
      "type": "object",
      "additionalProperties": false,
      "description": "Runtime defaults recorded for the image. Vole reads env as the job environment.",
      "properties": {
        "env": {"type": "object", "additionalProperties": {"type": "string"}},
        "workdir": {"type": "string", "description": "Default guest working directory for the image."},
        "user": {"type": "string", "description": "Default guest user for the image."},
        "entrypoint": {"type": "array", "items": {"type": "string"}, "description": "Default entrypoint recorded in the image."},
        "cmd": {"type": "array", "items": {"type": "string"}, "description": "Default command recorded in the image."},
        "policy": {"type": "string", "description": "Default egress policy preset name or YAML/JSON policy file path embedded in the image artifact."}
      }
    }
  },
  "$defs": {
    "bootstrap": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "catalog": {"type": "string", "description": "Built-in catalog source name, for example macos-27.3.1-arm64."},
        "url": {"type": "string", "description": "https://, http:// or file:// installation media URL."},
        "sha256": {"type": "string", "pattern": "^(sha256:)?[0-9a-fA-F]{64}$", "description": "Required with url."},
        "imageIndex": {"type": "integer", "minimum": 1, "description": "Windows only: image index in the ISO, default 1."},
        "productKey": {"type": "string", "description": "Windows only: optional product key for unattended Setup."}
      },
      "oneOf": [
        {"required": ["catalog"], "not": {"anyOf": [{"required": ["url"]}, {"required": ["sha256"]}]}},
        {"required": ["url", "sha256"], "not": {"required": ["catalog"]}}
      ]
    },
    "mounts": {
      "oneOf": [
        {"type": "object", "additionalProperties": {"type": "string"}, "description": "Map of id to guest target."},
        {"type": "array", "items": {"$ref": "#/$defs/mount"}}
      ]
    },
    "mount": {
      "type": "object",
      "additionalProperties": false,
      "required": ["id", "target"],
      "properties": {
        "id": {"type": "string", "description": "Letters, digits, '.', '_' or '-'; must not start with '.' or '-'."},
        "target": {"type": "string"}
      }
    },
    "step": {
      "oneOf": [
        {"type": "string", "const": "reboot"},
        {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "run": {"type": "string"},
            "copy": {
              "type": "object",
              "additionalProperties": false,
              "required": ["from", "to"],
              "properties": {
                "from": {"type": "string"},
                "to": {"type": "string"},
                "mode": {"type": "string", "description": "Octal, for example 0755."},
                "owner": {"type": "string"}
              }
            },
            "reboot": {"type": "object", "additionalProperties": false, "properties": {"timeout": {"type": "string"}}},
            "workdir": {"type": "string"},
            "user": {"type": "string"},
            "shell": {"type": "string"},
            "timeout": {"type": "string"},
            "cache": {"type": "boolean", "description": "Step-level cache checkpoint for run or copy steps; not valid on reboot."},
            "env": {"type": "object", "additionalProperties": {"type": "string"}},
            "secrets": {"type": "array", "items": {"type": "string"}},
            "caches": {"type": "array", "items": {"type": "string"}}
          },
          "oneOf": [
            {"required": ["run"]},
            {"required": ["copy"]},
            {"required": ["reboot"]}
          ]
        }
      ]
    }
  }
}
`
