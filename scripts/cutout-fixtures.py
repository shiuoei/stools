"""Extract the pinned public benchmark rows without decoding or altering images."""
import os
from pathlib import Path
import sys

root = Path(os.environ["STOOLS_CUTOUT_BENCH"]).resolve()
if root != Path(__file__).resolve().parents[1] / "build" / "releases":
    raise ValueError("unexpected benchmark root")
cache = root / "_cache" / "cutout"
sys.path.insert(0, str(cache / "parquet-reader"))
import duckdb

with duckdb.connect(config={"temp_directory": str(root / "_tmp"), "threads": 1}) as db:
    for name, count in (("products", 120), ("portrait", 30)):
        dest = cache / name
        dest.mkdir(exist_ok=True)
        if dest.resolve() != dest:
            raise ValueError("unexpected fixture directory")
        rows = db.execute(
            "SELECT image.bytes, mask.bytes FROM read_parquet(?) LIMIT ?",
            [str(cache / (name + ".parquet")), count],
        ).fetchall()
        if len(rows) != count:
            raise ValueError("incomplete public dataset")
        for index, pair in enumerate(rows):
            for ext, data in zip(("img", "png"), pair):
                path = dest / f"{index:03d}.{ext}"
                if path.exists():
                    if path.read_bytes() != data:
                        raise ValueError("fixture has changed")
                else:
                    with path.open("xb") as f:
                        f.write(data)
