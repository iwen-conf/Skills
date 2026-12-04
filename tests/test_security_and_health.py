from __future__ import annotations

import datetime as dt
import importlib.util
import json
import sys
from pathlib import Path
from types import ModuleType

import pytest

REPO_ROOT = Path(__file__).resolve().parents[1]
SECURITY_SCAN_PATH = REPO_ROOT / "skills" / "arc-audit" / "scripts" / "security-scan.py"
GITHUB_HEALTH_PATH = REPO_ROOT / "skills" / "arc-plan" / "scripts" / "github_health.py"


def _load_module(name: str, path: Path) -> ModuleType:
    spec = importlib.util.spec_from_file_location(name, path)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules[name] = mod
    spec.loader.exec_module(mod)
    return mod


def test_security_scan_summarizers_and_aggregation(tmp_path: Path) -> None:
    sec = _load_module("security_scan_mod", SECURITY_SCAN_PATH)

    gitleaks_p = tmp_path / "gitleaks.json"
    gitleaks_p.write_text(
        json.dumps([{"RuleID": "aws-key"}, {"RuleID": "generic-secret"}]),
        encoding="utf-8",
    )
    assert sec.summarize_gitleaks(gitleaks_p) == {
        "finding_count": 2,
        "severity_counts": {"high": 2},
    }

    trivy_p = tmp_path / "trivy.json"
    trivy_p.write_text(
        json.dumps(
            {
                "Results": [
                    {
                        "Vulnerabilities": [{"Severity": "CRITICAL"}],
                        "Misconfigurations": [{"Severity": "MEDIUM"}],
                        "Secrets": [{"Severity": "HIGH"}],
                    }
                ]
            }
        ),
        encoding="utf-8",
    )
    assert sec.summarize_trivy(trivy_p) == {
        "finding_count": 3,
        "severity_counts": {"critical": 1, "medium": 1, "high": 1},
    }

    semgrep_p = tmp_path / "semgrep.json"
    semgrep_p.write_text(
        json.dumps(
            {
                "results": [
                    {"extra": {"severity": "ERROR"}},
                    {"extra": {"severity": "WARNING"}},
                ]
            }
        ),
        encoding="utf-8",
    )
    assert sec.summarize_semgrep(semgrep_p) == {
        "finding_count": 2,
        "severity_counts": {"high": 1, "medium": 1},
    }

    gosec_p = tmp_path / "gosec.json"
    gosec_p.write_text(json.dumps({"Issues": [{"severity": "HIGH"}]}), encoding="utf-8")
    assert sec.summarize_gosec(gosec_p) == {
        "finding_count": 1,
        "severity_counts": {"high": 1},
    }

    npm_p = tmp_path / "npm.json"
    npm_p.write_text(
        json.dumps(
            {
                "metadata": {
                    "vulnerabilities": {"critical": 1, "moderate": 2, "total": 3}
                }
            }
        ),
        encoding="utf-8",
    )
    assert sec.summarize_npm_audit(npm_p) == {
        "finding_count": 3,
        "severity_counts": {"critical": 1, "medium": 2},
    }

    nuclei_p = tmp_path / "nuclei.jsonl"
    nuclei_p.write_text(
        json.dumps({"info": {"severity": "high"}}) + "\n", encoding="utf-8"
    )
    assert sec.summarize_nuclei(nuclei_p) == {
        "finding_count": 1,
        "severity_counts": {"high": 1},
    }

    zap_p = tmp_path / "zap.json"
    zap_p.write_text(
        json.dumps({"site": [{"alerts": [{"riskdesc": "Medium (High)"}]}]}),
        encoding="utf-8",
    )
    assert sec.summarize_zap(zap_p) == {
        "finding_count": 1,
        "severity_counts": {"medium": 1},
    }

    assert (
        sec.local_url_for_docker("http://localhost:8080/api")
        == "http://host.docker.internal:8080/api"
    )
    assert (
        sec.local_url_for_docker("https://example.com/api") == "https://example.com/api"
    )

    agg = sec.aggregate(
        [
            {"finding_count": 2, "severity_counts": {"high": 2}},
            {"finding_count": 3, "severity_counts": {"critical": 1, "medium": 2}},
        ]
    )
    assert agg == {
        "finding_count": 5,
        "severity_counts": {"critical": 1, "high": 2, "medium": 2},
    }

    md = sec.render_markdown(
        {
            "project_path": str(tmp_path),
            "generated_at": "2026-12-04T00:00:00Z",
            "mode": "quick",
            "target_url": None,
            "openapi": None,
            "aggregate": agg,
            "results": [
                {
                    "name": "gitleaks",
                    "status": "ok",
                    "exit_code": 0,
                    "finding_count": 2,
                    "severity_counts": {"high": 2},
                    "raw": "raw/gitleaks.json",
                }
            ],
            "skipped": [{"tool": "zap", "reason": "skipped in quick"}],
        },
        tmp_path,
    )
    assert "# Security Report" in md
    assert "gitleaks" in md
    assert "skipped in quick" in md


def test_github_health_slug_bot_and_assess_rules() -> None:
    gh = _load_module("github_health_mod", GITHUB_HEALTH_PATH)

    assert gh.parse_repo_slug("owner/repo") == ("owner", "repo")
    assert gh.parse_repo_slug("https://github.com/owner/repo.git") == ("owner", "repo")
    with pytest.raises(ValueError):
        gh.parse_repo_slug("invalid-only-one-segment")

    assert gh.is_bot({"author": {"type": "Bot", "login": "dependabot[bot]"}}) is True
    assert (
        gh.is_bot(
            {
                "author": {"type": "User", "login": "alice"},
                "commit": {"author": {"name": "Alice"}},
            }
        )
        is False
    )

    now = dt.datetime(2026, 12, 4, 0, 0, 0, tzinfo=dt.timezone.utc)
    healthy = gh.assess(
        "acme/good",
        {
            "full_name": "acme/good",
            "html_url": "https://github.com/acme/good",
            "archived": False,
            "disabled": False,
            "description": "Fast typed library",
            "license": {"spdx_id": "MIT"},
            "pushed_at": "2026-11-20T00:00:00Z",
        },
        [
            {
                "sha": "abcdef123456",
                "author": {"type": "User", "login": "alice"},
                "commit": {"author": {"name": "Alice", "date": "2026-11-20T00:00:00Z"}},
            }
        ],
        [{"published_at": "2026-10-01T00:00:00Z", "tag_name": "v1.4.0"}],
        now,
    )
    assert healthy["maintenance_tier"] == "active"
    assert healthy["license_spdx_github_metadata"] == "MIT"
    assert healthy["last_stable_release"]["tag"] == "v1.4.0"
    assert not any("STALE_" in w for w in healthy["warnings"])

    stale = gh.assess(
        "acme/old",
        {
            "full_name": "acme/old",
            "html_url": "https://github.com/acme/old",
            "archived": True,
            "description": "This package is deprecated; superseded by acme/new",
            "license": {"spdx_id": "NOASSERTION"},
        },
        [
            {
                "sha": "111122223333",
                "author": {"type": "User", "login": "bob"},
                "commit": {"author": {"name": "Bob", "date": "2022-01-01T00:00:00Z"}},
            }
        ],
        [],
        now,
    )
    assert stale["maintenance_tier"] == "reject-36m"
    joined_warnings = "\n".join(stale["warnings"])
    assert "ARCHIVED_OR_DISABLED" in joined_warnings
    assert "DEPRECATION_HINT" in joined_warnings
    assert "LICENSE_UNKNOWN" in joined_warnings
    assert "STALE_36M" in joined_warnings
    assert "NO_STABLE_RELEASE" in joined_warnings
