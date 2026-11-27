#!/usr/bin/env python3
"""
下载最近800期双色球历史开奖，并生成：
1) ssq_history_800.csv：期号、日期、红球1-6、蓝球
2) data.csv：仅六个红球，兼容当前 main.go 的 loadDraws()
仅使用 Python 标准库。
"""
import csv
import io
import urllib.request
from pathlib import Path

URL = "https://raw.githubusercontent.com/cs4745/PickWise/main/data/ssq.csv"
COUNT = 800

# 该公开归档快照截至2026-11-15（2026131期）。
# 用官方开奖页面已公布的2026132、2026133补齐快照之后的两期。
LATEST_OFFICIAL = [
    ["2026133", "2026-11-19", "07 10 11 14 21 26", "13", "中国福利彩票开奖公告"],
    ["2026132", "2026-11-17", "05 09 13 17 18 21", "11", "中国福利彩票开奖公告"],
]

def validate(issue, date, front, back):
    reds = [int(x) for x in front.split()]
    blue = int(back)
    if len(reds) != 6 or len(set(reds)) != 6 or any(x < 1 or x > 33 for x in reds):
        raise ValueError(f"{issue} 红球数据异常：{front}")
    if not 1 <= blue <= 16:
        raise ValueError(f"{issue} 蓝球数据异常：{back}")
    if reds != sorted(reds):
        raise ValueError(f"{issue} 红球未升序：{front}")

def main():
    req = urllib.request.Request(URL, headers={"User-Agent": "Mozilla/5.0"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        raw = resp.read().decode("utf-8-sig")

    rows = list(csv.DictReader(io.StringIO(raw)))
    records = []
    for row in rows:
        issue = row["issue"].strip()
        date = row["date"].strip()
        front = row["front"].strip()
        back = row["back"].strip()
        validate(issue, date, front, back)
        records.append([issue, date, front, back, row.get("source", "").strip()])

    # 归档当前首期为2026131；补入官方已公布的2026132、2026133。
    by_issue = {r[0]: r for r in records}
    for r in LATEST_OFFICIAL:
        validate(*r[:4])
        by_issue[r[0]] = r

    records = sorted(by_issue.values(), key=lambda r: int(r[0]), reverse=True)[:COUNT]
    if len(records) != COUNT:
        raise RuntimeError(f"数据不足：只取得 {len(records)} 期")

    # 完整历史表：新到旧，便于核对期号与日期。
    with open("data/raw/ssq_history_800.csv", "w", newline="", encoding="utf-8-sig") as f:
        w = csv.writer(f)
        w.writerow(["issue", "date", "red1", "red2", "red3", "red4", "red5", "red6", "blue"])
        for issue, date, front, back, _source in records:
            w.writerow([issue, date, *[f"{int(x):02d}" for x in front.split()], f"{int(back):02d}"])

    # 当前 main.go 的 loadDraws() 要求每行恰好六个逗号分隔整数。
    with open("data/processed/red_only_legacy.csv", "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        for _issue, _date, front, _back, _source in reversed(records):
            w.writerow([f"{int(x):02d}" for x in front.split()])

    print("完成：800期双色球数据已生成")
    print(f"最新：{records[0][0]} {records[0][1]} {records[0][2]} 蓝球{records[0][3]}")
    print(f"最早：{records[-1][0]} {records[-1][1]} {records[-1][2]} 蓝球{records[-1][3]}")
    print("文件：data/raw/ssq_history_800.csv（完整记录）；data/processed/red_only_legacy.csv（旧版红球数据）")

if __name__ == "__main__":
    main()
