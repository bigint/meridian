//! The Unicode classes `\p{…}` may name, as RE2 and Go's `regexp/syntax`
//! know them: the general categories, the scripts, `Any`, `Assigned` and
//! `ASCII`, and the categories' long aliases (`\p{Letter}`). Names are
//! matched ignoring case after the first letter, spaces, hyphens and
//! underscores, so `\p{old_italic}` is `\p{Olditalic}`.

/// Whether `name` names a class.
pub(super) fn is_class(name: &str) -> bool {
    NAMES.binary_search(&canonical(name).as_str()).is_ok()
}

/// `name` with its first letter in capitals, the rest in small letters, and
/// no spaces, hyphens or underscores.
fn canonical(name: &str) -> String {
    let mut out = String::with_capacity(name.len());
    for c in name.chars().filter(|c| !matches!(c, '_' | '-' | ' ')) {
        if out.is_empty() {
            out.push(c.to_ascii_uppercase());
        } else {
            out.push(c.to_ascii_lowercase());
        }
    }
    out
}

/// Every class name in canonical form, sorted, from Go 1.27's `unicode`
/// tables (Unicode 17).
#[rustfmt::skip]
const NAMES: [&str; 257] = [
    "Adlam", "Ahom", "Anatolianhieroglyphs", "Any", "Arabic", "Armenian", "Ascii", "Assigned",
    "Avestan", "Balinese", "Bamum", "Bassavah", "Batak", "Bengali", "Beriaerfe", "Bhaiksuki",
    "Bopomofo", "Brahmi", "Braille", "Buginese", "Buhid", "C", "Canadianaboriginal", "Carian",
    "Casedletter", "Caucasianalbanian", "Cc", "Cf", "Chakma", "Cham", "Cherokee", "Chorasmian",
    "Closepunctuation", "Cn", "Cntrl", "Co", "Combiningmark", "Common", "Connectorpunctuation",
    "Control", "Coptic", "Cs", "Cuneiform", "Currencysymbol", "Cypriot", "Cyprominoan",
    "Cyrillic", "Dashpunctuation", "Decimalnumber", "Deseret", "Devanagari", "Digit",
    "Divesakuru", "Dogra", "Duployan", "Egyptianhieroglyphs", "Elbasan", "Elymaic",
    "Enclosingmark", "Ethiopic", "Finalpunctuation", "Format", "Garay", "Georgian",
    "Glagolitic", "Gothic", "Grantha", "Greek", "Gujarati", "Gunjalagondi", "Gurmukhi",
    "Gurungkhema", "Han", "Hangul", "Hanifirohingya", "Hanunoo", "Hatran", "Hebrew",
    "Hiragana", "Imperialaramaic", "Inherited", "Initialpunctuation", "Inscriptionalpahlavi",
    "Inscriptionalparthian", "Javanese", "Kaithi", "Kannada", "Katakana", "Kawi", "Kayahli",
    "Kharoshthi", "Khitansmallscript", "Khmer", "Khojki", "Khudawadi", "Kiratrai", "L", "Lao",
    "Latin", "Lc", "Lepcha", "Letter", "Letternumber", "Limbu", "Lineara", "Linearb",
    "Lineseparator", "Lisu", "Ll", "Lm", "Lo", "Lowercaseletter", "Lt", "Lu", "Lycian",
    "Lydian", "M", "Mahajani", "Makasar", "Malayalam", "Mandaic", "Manichaean", "Marchen",
    "Mark", "Masaramgondi", "Mathsymbol", "Mc", "Me", "Medefaidrin", "Meeteimayek",
    "Mendekikakui", "Meroiticcursive", "Meroitichieroglyphs", "Miao", "Mn", "Modi",
    "Modifierletter", "Modifiersymbol", "Mongolian", "Mro", "Multani", "Myanmar", "N",
    "Nabataean", "Nagmundari", "Nandinagari", "Nd", "Newa", "Newtailue", "Nko", "Nl", "No",
    "Nonspacingmark", "Number", "Nushu", "Nyiakengpuachuehmong", "Ogham", "Olchiki",
    "Oldhungarian", "Olditalic", "Oldnortharabian", "Oldpermic", "Oldpersian", "Oldsogdian",
    "Oldsoutharabian", "Oldturkic", "Olduyghur", "Olonal", "Openpunctuation", "Oriya", "Osage",
    "Osmanya", "Other", "Otherletter", "Othernumber", "Otherpunctuation", "Othersymbol", "P",
    "Pahawhhmong", "Palmyrene", "Paragraphseparator", "Paucinhau", "Pc", "Pd", "Pe", "Pf",
    "Phagspa", "Phoenician", "Pi", "Po", "Privateuse", "Ps", "Psalterpahlavi", "Punct",
    "Punctuation", "Rejang", "Runic", "S", "Samaritan", "Saurashtra", "Sc", "Separator",
    "Sharada", "Shavian", "Siddham", "Sidetic", "Signwriting", "Sinhala", "Sk", "Sm", "So",
    "Sogdian", "Sorasompeng", "Soyombo", "Spaceseparator", "Spacingmark", "Sundanese",
    "Sunuwar", "Surrogate", "Sylotinagri", "Symbol", "Syriac", "Tagalog", "Tagbanwa", "Taile",
    "Taitham", "Taiviet", "Taiyo", "Takri", "Tamil", "Tangsa", "Tangut", "Telugu", "Thaana",
    "Thai", "Tibetan", "Tifinagh", "Tirhuta", "Titlecaseletter", "Todhri", "Tolongsiki",
    "Toto", "Tulutigalari", "Ugaritic", "Unassigned", "Uppercaseletter", "Vai", "Vithkuqi",
    "Wancho", "Warangciti", "Yezidi", "Yi", "Z", "Zanabazarsquare", "Zl", "Zp", "Zs",
];
