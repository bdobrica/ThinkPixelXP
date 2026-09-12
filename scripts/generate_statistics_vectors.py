"""Independent numerical references; regenerate only with pinned dev packages."""
import argparse
import json
from pathlib import Path

import scipy
from scipy import stats
import statsmodels
from statsmodels.stats.proportion import confint_proportions_2indep


def generate():
    rows = []
    for a, b in [([1, 2, 3, 4, 5], [2, 4, 6, 8, 10]),
                 ([1, 1, 1, 1], [0, 2, 3, 7, 9])]:
        ci = stats.ttest_ind(b, a, equal_var=False).confidence_interval(0.95)
        rows.append(dict(kind="continuous", control=a, candidate=b,
                         lower=float(ci.low), upper=float(ci.high)))
    for ca, na, cb, nb in [(0, 100, 0, 100), (100, 100, 100, 100),
                           (40, 100, 55, 120), (1, 1000, 4, 800)]:
        low, high = confint_proportions_2indep(cb, nb, ca, na, method="newcomb")
        rows.append(dict(kind="binary", control=[ca, na], candidate=[cb, nb],
                         lower=float(low), upper=float(high)))
    return dict(scipy=scipy.__version__, statsmodels=statsmodels.__version__, vectors=rows)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    target = Path(__file__).resolve().parents[1] / "statistics/testdata/numerical.json"
    value = json.dumps(generate(), indent=2) + "\n"
    if args.check:
        if target.read_text() != value:
            raise SystemExit("statistics numerical fixtures drifted")
    else:
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(value)
