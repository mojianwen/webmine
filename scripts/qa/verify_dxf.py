"""用 ezdxf 严格模式校验 webMine 导出的 DXF。

用法（需先 `pip install ezdxf`）：
    python scripts/qa/verify_dxf.py <file.dxf> [more.dxf ...]
    python scripts/qa/verify_dxf.py .tmp-b07/*.dxf

判据说明：裸字符串断言只能证明"文件里有某些片段"，证明不了结构合法
（比如 POLYLINE 少了 SEQEND 也照样能命中）。ezdxf 是社区公认的 DXF 解析库，
它读得通，AutoCAD / 中望 / 浩辰基本就打得开。
"""
import glob
import sys
from collections import Counter

try:
    import ezdxf
    from ezdxf import recover
except ImportError:
    sys.exit("需要 ezdxf：pip install ezdxf")

# 等高线图层：z 必须保留（3D POLYLINE 写错时 z 会全变 0）
CONTOUR_LAYER_HINT = "CONTOUR"


def check(f):
    print("=" * 60)
    print(f.split("\\")[-1].split("/")[-1])
    fail = 0
    try:
        doc = ezdxf.readfile(f)
        print(f"  DXF version : {doc.dxfversion}  (AC1009 = R12)")
    except Exception as e:
        print(f"  !! 严格解析失败: {e}")
        try:
            doc, auditor = recover.readfile(f)
            print(f"  recover 成功, errors={len(auditor.errors)} fixes={len(auditor.fixes)}")
            for err in auditor.errors[:5]:
                print("   ", err)
        except Exception as e2:
            print(f"  !! recover 也失败: {e2}")
        return 1

    msp = doc.modelspace()
    print(f"  layers      : {[l.dxf.name for l in doc.layers]}")
    print(f"  entities    : {dict(Counter(e.dxftype() for e in msp))}")

    # 包围盒：CAD 打开后 zoom extents 就靠它（不写 $EXTMIN/$EXTMAX 会停在原点 → 空图）
    try:
        bb = doc.header.get("$EXTMIN"), doc.header.get("$EXTMAX")
        print(f"  $EXTMIN     : {tuple(round(v, 3) for v in bb[0])}")
        print(f"  $EXTMAX     : {tuple(round(v, 3) for v in bb[1])}")
    except Exception as e:
        print(f"  !! $EXTMIN/$EXTMAX 缺失: {e}")
        fail += 1

    # 逐图层看实体数与 z 值
    for lay in sorted({e.dxf.layer for e in msp}):
        ents = [e for e in msp if e.dxf.layer == lay]
        pt_count, zs = 0, []
        for e in ents:
            if e.dxftype() == "POLYLINE":
                for v in e.vertices:
                    pt_count += 1
                    zs.append(round(v.dxf.location.z, 3))
        zinfo = f"  z∈[{min(zs)}, {max(zs)}]" if zs else ""
        print(f"    {lay:16s} {len(ents):4d} 实体  {pt_count:6d} 顶点{zinfo}")
        if zs and all(z == 0 for z in zs) and CONTOUR_LAYER_HINT in lay:
            print("      !! 等高线的 z 全为 0（3D polyline 标志没写对）")
            fail += 1

    texts = [e.dxf.text for e in msp if e.dxftype() == "TEXT"]
    if texts:
        print(f"  text sample : {texts[:4]}")
        bad = [t for t in texts if "?" in t]
        if bad:
            print(f"  !! 含降级字符的文字（R12 中文乱码兜底）: {bad[:3]}")
            fail += 1

    auditor = doc.audit()
    print(f"  audit       : errors={len(auditor.errors)} fixes={len(auditor.fixes)}")
    if auditor.errors:
        for err in auditor.errors[:5]:
            print("   ", err)
        fail += 1
    return fail


def main():
    args = sys.argv[1:]
    if not args:
        sys.exit(__doc__)
    files = []
    for a in args:
        files.extend(sorted(glob.glob(a)) if any(c in a for c in "*?[") else [a])
    if not files:
        sys.exit("没有匹配到任何 .dxf 文件")

    fails = sum(check(f) for f in files)
    print("=" * 60)
    print("RESULT:", "ALL PASS" if fails == 0 else f"{fails} 项未通过")
    return 1 if fails else 0


if __name__ == "__main__":
    sys.exit(main())
