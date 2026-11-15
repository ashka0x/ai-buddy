"""Check statement coverage for all packages, including zero-covered code."""

from pathlib import Path
import sys


def coverage(path: Path) -> tuple[int, int]:
    lines = path.read_text().splitlines()
    if not lines or not lines[0].startswith("mode: "):
        raise ValueError("expected a Go coverage profile")
    # -coverpkg=./... can repeat a source block in several test binaries.
    # Count each block once, considering it covered if any binary executed it.
    blocks: dict[str, tuple[int, bool]] = {}
    for line in lines[1:]:
        location, statements, count = line.split()
        size, hit = int(statements), int(count) > 0
        previous = blocks.get(location)
        if previous is not None:
            if previous[0] != size:
                raise ValueError(f"inconsistent block size: {location}")
            hit = hit or previous[1]
        blocks[location] = size, hit
    total = sum(size for size, _ in blocks.values())
    covered = sum(size for size, hit in blocks.values() if hit)
    if total == 0:
        raise ValueError("coverage profile has no statements")
    return covered, total


if __name__ == "__main__":
    covered, total = coverage(Path(sys.argv[1] if len(sys.argv) > 1 else "coverage.out"))
    print(f"Go statements: {covered}/{total} = {100 * covered / total:.2f}%")
    # Compare integers: 80.00% fails; rounding cannot turn a failure into success.
    if covered * 100 <= total * 80:
        sys.exit("coverage must be strictly greater than 80%")
