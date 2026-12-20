// SPDX-License-Identifier: GPL-2.0-only
// Developer-side only. Regenerate with: swift tools/s1-wake-pinyin.swift
// Single-character readings are suggestions. Users can edit polyphonic names.
import Foundation

let chars = (0x4e00...0x9fff).map { String(UnicodeScalar($0)!) }
let readings = chars.joined(separator:" ").applyingTransform(.mandarinToLatin, reverse:false)!
    .precomposedStringWithCanonicalMapping.components(separatedBy:" ")
precondition(chars.count == readings.count)
let groups = ["aāáǎà","oōóǒò","eēéěè","iīíǐì","uūúǔù","vǖǘǚǜ"].map { Array($0) }
var result = [String: String]()
for (c, raw) in zip(chars, readings) {
    var tone = 5
    var text = ""
    for letter in raw {
        var base = letter == "ü" ? "v" : letter
        for group in groups {
            if let index = group.firstIndex(of: letter), index > 0 {
                base = group[0]
                tone = index
            }
        }
        text.append(base)
    }
    if text.allSatisfy({ $0 >= "a" && $0 <= "z" }) {
        result[text + String(tone), default:""] += c
    }
}
let data = result.keys.sorted().map { $0 + " " + result[$0]! }.joined(separator:"\n")
try data.write(toFile:"app/webui/assets/s1-pinyin.txt", atomically:true, encoding:.utf8)
