"""Mandarin normalization and phone IDs for the Matcha zh_en dictionary."""

import re
import unicodedata

DIGITS = "零一二三四五六七八九"
LETTERS = "诶 比 西 迪 伊 艾弗 吉 艾尺 爱 杰 开 艾勒 艾姆 恩 欧 批 丘 阿尔 艾斯 提 优 维 达不溜 艾克斯 歪 贼德".split()
PUNCT = ",.;:!?"
REPLACE = str.maketrans({"。": ".", "、": ",", "−": "-", "\n": ".", "°": "度"})
# Keep the value together with 百分之. The acoustic model sometimes repeats
# syllables if it predicts these phrases in the same pass as a device name.
PHRASE = re.compile(
    r"(百分之负?[零一二三四五六七八九十百千万亿点]+|已关闭(?=[,.;:!?]|$))"
)


def digits(s):
    return "".join(DIGITS[int(d)] for d in s)


def integer(s):
    if len(s) > 8 or s.startswith("0"):
        return digits(s)
    if len(s) > 4:
        tail = int(s[-4:])
        high = integer(s[:-4]) + "万"
        if not tail:
            return high
        low = integer(str(tail))
        if 10 <= tail < 20:
            low = "一" + low
        return high + ("零" if tail < 1000 else "") + low
    out = ""
    for index, char in enumerate(s):
        power = len(s) - 1 - index
        if char != "0":
            if index and s[index - 1] == "0":
                out += "零"
            if not (power == 1 and index == 0 and char == "1"):
                out += DIGITS[int(char)]
            out += ("", "十", "百", "千")[power]
    return out


def clock(match):
    h, m, s = match.groups()
    spoken = integer(str(int(h))) + "点"
    if int(m) or s:
        spoken += (integer(m) if int(m) else "零") + "分"
    else:
        spoken += "整"
    return spoken + (integer(str(int(s))) + "秒" if s else "")


def number(match):
    sign, whole, fraction, unit = match.groups()
    prefix = "百分之" if unit == "%" else ""
    if sign:
        prefix += "零下" if unit == "度" else "负"
    spoken = digits(whole) if unit == "年" and len(whole) == 4 else integer(whole)
    if fraction:
        spoken += "点" + digits(fraction)
    return prefix + spoken + (unit if unit and unit != "%" else "")


def normalize(text):
    text = unicodedata.normalize("NFKC", text).replace("°C", "度").translate(REPLACE)
    text = re.sub(r"(?<![0-9])([01]?[0-9]|2[0-3]):([0-5][0-9])(?::([0-5][0-9]))?(?![0-9])", clock, text)
    text = re.sub(r"(-?)([0-9]+)(?:\.([0-9]+))?(?: *([%年度]))?", number, text)
    text = re.sub("[a-zA-Z]", lambda m: LETTERS[ord(m[0].upper()) - 65], text)
    text = re.sub(r"\s+", "", text)
    return re.sub(r"[,.;:!?]+", lambda m: m[0][-1], text)


class Frontend:
    def __init__(self, path):
        tokens = {}
        with (path / "matcha_zh_en_tokens.txt").open(encoding="utf-8") as f:
            for row in f:
                phone, index = row.rstrip().rsplit(" ", 1)
                tokens[phone] = int(index)
        self.punct = {c: tokens[c] for c in PUNCT}
        self.lexicon = {}
        with (path / "matcha_zh_en_lexicon.txt").open(encoding="utf-8") as f:
            for row in f:
                if not row.strip() or row.startswith("#") or "||" in row:
                    continue
                word, *phones = row.split()
                ids = [tokens[p] for p in phones if p in tokens]
                if ids:
                    self.lexicon[word] = ids
        self.longest = max(map(len, self.lexicon))

    def encode(self, text):
        for phrase in PHRASE.split(normalize(text)):
            phrase = phrase.lstrip(PUNCT)
            if phrase:
                yield from self._encode_phrase(phrase)

    def _encode_phrase(self, text):
        ids = []
        i = 0
        while i < len(text):
            c = text[i]
            if c in PUNCT:
                i += 1
                if ids:
                    ids.append(self.punct[c])
                    if len(ids) >= 7:
                        yield ids
                        ids = []
                continue
            for end in range(min(len(text), i + self.longest), i, -1):
                phones = self.lexicon.get(text[i:end])
                if phones:
                    if ids and len(ids) + len(phones) > 21:
                        # Prefer an earlier comma to breaking up a number and its unit.
                        split = max((j + 1 for j, p in enumerate(ids)
                                     if p in self.punct.values()), default=len(ids))
                        yield ids[:split]
                        ids = ids[split:]
                    ids.extend(phones)
                    i = end
                    break
            else:
                i += 1
        if ids:
            if ids[-1] not in self.punct.values():
                ids.append(self.punct["."])
            yield ids
