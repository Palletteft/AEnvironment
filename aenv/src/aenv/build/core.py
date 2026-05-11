from dataclasses import asdict, dataclass, field
from typing import Any, Dict, Optional


@dataclass
class BuildRequest:
    config_dir: str
    work_dir: str
    image_name: str
    image_tag: str
    build_type: str
    build_config: Dict[str, Any] = field(default_factory=dict)
    env_build_config: Dict[str, Any] = field(default_factory=dict)
    push: bool = False

    def to_dict(self) -> Dict[str, Any]:
        return asdict(self)

    @classmethod
    def from_dict(cls, value: Dict[str, Any]) -> "BuildRequest":
        return cls(
            config_dir=value.get("config_dir") or ".",
            work_dir=value["work_dir"],
            image_name=value["image_name"],
            image_tag=value["image_tag"],
            build_type=value.get("build_type", "remote"),
            build_config=dict(value.get("build_config") or {}),
            env_build_config=dict(value.get("env_build_config") or {}),
            push=bool(value.get("push", False)),
        )


@dataclass
class BuildResult:
    success: bool
    image: str = ""
    duration: float = 0.0
    task_id: str = ""
    route_target: str = ""
    error: Optional[str] = None

    def to_dict(self) -> Dict[str, Any]:
        return asdict(self)
