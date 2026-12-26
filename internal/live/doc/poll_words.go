package doc

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// accented lists lower case letters with their canonical decomposition: Latin with Vietnamese, Greek, Cyrillic and kana.
const accented = "àa\u0300 áa\u0301 âa\u0302 ãa\u0303 äa\u0308 åa\u030a çc\u0327 èe\u0300 ée\u0301 êe\u0302 ëe\u0308 ìi\u0300 íi\u0301 îi\u0302 ïi\u0308 ñn\u0303 òo\u0300 " +
	"óo\u0301 ôo\u0302 õo\u0303 öo\u0308 ùu\u0300 úu\u0301 ûu\u0302 üu\u0308 ýy\u0301 ÿy\u0308 āa\u0304 ăa\u0306 ąa\u0328 ćc\u0301 ĉc\u0302 ċc\u0307 čc\u030c " +
	"ďd\u030c ēe\u0304 ĕe\u0306 ėe\u0307 ęe\u0328 ěe\u030c ĝg\u0302 ğg\u0306 ġg\u0307 ģg\u0327 ĥh\u0302 ĩi\u0303 īi\u0304 ĭi\u0306 įi\u0328 ĵj\u0302 ķk\u0327 " +
	"ĺl\u0301 ļl\u0327 ľl\u030c ńn\u0301 ņn\u0327 ňn\u030c ōo\u0304 ŏo\u0306 őo\u030b ŕr\u0301 ŗr\u0327 řr\u030c śs\u0301 ŝs\u0302 şs\u0327 šs\u030c ţt\u0327 " +
	"ťt\u030c ũu\u0303 ūu\u0304 ŭu\u0306 ůu\u030a űu\u030b ųu\u0328 ŵw\u0302 ŷy\u0302 źz\u0301 żz\u0307 žz\u030c ơo\u031b ưu\u031b ǎa\u030c ǐi\u030c ǒo\u030c " +
	"ǔu\u030c ǖu\u0308\u0304 ǘu\u0308\u0301 ǚu\u0308\u030c ǜu\u0308\u0300 ǟa\u0308\u0304 ǡa\u0307\u0304 ǣæ\u0304 ǧg\u030c ǩk\u030c ǫo\u0328 ǭo\u0328\u0304 ǯʒ\u030c " +
	"ǰj\u030c ǵg\u0301 ǹn\u0300 ǻa\u030a\u0301 ǽæ\u0301 ǿø\u0301 ȁa\u030f ȃa\u0311 ȅe\u030f ȇe\u0311 ȉi\u030f ȋi\u0311 ȍo\u030f ȏo\u0311 ȑr\u030f ȓr\u0311 ȕu\u030f " +
	"ȗu\u0311 șs\u0326 țt\u0326 ȟh\u030c ȧa\u0307 ȩe\u0327 ȫo\u0308\u0304 ȭo\u0303\u0304 ȯo\u0307 ȱo\u0307\u0304 ȳy\u0304 ΅¨\u0301 ΐι\u0308\u0301 άα\u0301 έε\u0301 " +
	"ήη\u0301 ίι\u0301 ΰυ\u0308\u0301 ϊι\u0308 ϋυ\u0308 όο\u0301 ύυ\u0301 ώω\u0301 ϓϒ\u0301 ϔϒ\u0308 йи\u0306 ѐе\u0300 ёе\u0308 ѓг\u0301 їі\u0308 ќк\u0301 ѝи\u0300 " +
	"ўу\u0306 ѷѵ\u030f ӂж\u0306 ӑа\u0306 ӓа\u0308 ӗе\u0306 ӛә\u0308 ӝж\u0308 ӟз\u0308 ӣи\u0304 ӥи\u0308 ӧо\u0308 ӫө\u0308 ӭэ\u0308 ӯу\u0304 ӱу\u0308 ӳу\u030b " +
	"ӵч\u0308 ӹы\u0308 ḁa\u0325 ḃb\u0307 ḅb\u0323 ḇb\u0331 ḉc\u0327\u0301 ḋd\u0307 ḍd\u0323 ḏd\u0331 ḑd\u0327 ḓd\u032d ḕe\u0304\u0300 ḗe\u0304\u0301 ḙe\u032d " +
	"ḛe\u0330 ḝe\u0327\u0306 ḟf\u0307 ḡg\u0304 ḣh\u0307 ḥh\u0323 ḧh\u0308 ḩh\u0327 ḫh\u032e ḭi\u0330 ḯi\u0308\u0301 ḱk\u0301 ḳk\u0323 ḵk\u0331 ḷl\u0323 ḹl\u0323\u0304 " +
	"ḻl\u0331 ḽl\u032d ḿm\u0301 ṁm\u0307 ṃm\u0323 ṅn\u0307 ṇn\u0323 ṉn\u0331 ṋn\u032d ṍo\u0303\u0301 ṏo\u0303\u0308 ṑo\u0304\u0300 ṓo\u0304\u0301 ṕp\u0301 ṗp\u0307 " +
	"ṙr\u0307 ṛr\u0323 ṝr\u0323\u0304 ṟr\u0331 ṡs\u0307 ṣs\u0323 ṥs\u0301\u0307 ṧs\u030c\u0307 ṩs\u0323\u0307 ṫt\u0307 ṭt\u0323 ṯt\u0331 ṱt\u032d ṳu\u0324 ṵu\u0330 " +
	"ṷu\u032d ṹu\u0303\u0301 ṻu\u0304\u0308 ṽv\u0303 ṿv\u0323 ẁw\u0300 ẃw\u0301 ẅw\u0308 ẇw\u0307 ẉw\u0323 ẋx\u0307 ẍx\u0308 ẏy\u0307 ẑz\u0302 ẓz\u0323 ẕz\u0331 " +
	"ẖh\u0331 ẗt\u0308 ẘw\u030a ẙy\u030a ẛſ\u0307 ạa\u0323 ảa\u0309 ấa\u0302\u0301 ầa\u0302\u0300 ẩa\u0302\u0309 ẫa\u0302\u0303 ậa\u0323\u0302 ắa\u0306\u0301 " +
	"ằa\u0306\u0300 ẳa\u0306\u0309 ẵa\u0306\u0303 ặa\u0323\u0306 ẹe\u0323 ẻe\u0309 ẽe\u0303 ếe\u0302\u0301 ềe\u0302\u0300 ểe\u0302\u0309 ễe\u0302\u0303 ệe\u0323\u0302 " +
	"ỉi\u0309 ịi\u0323 ọo\u0323 ỏo\u0309 ốo\u0302\u0301 ồo\u0302\u0300 ổo\u0302\u0309 ỗo\u0302\u0303 ộo\u0323\u0302 ớo\u031b\u0301 ờo\u031b\u0300 ởo\u031b\u0309 " +
	"ỡo\u031b\u0303 ợo\u031b\u0323 ụu\u0323 ủu\u0309 ứu\u031b\u0301 ừu\u031b\u0300 ửu\u031b\u0309 ữu\u031b\u0303 ựu\u031b\u0323 ỳy\u0300 ỵy\u0323 ỷy\u0309 ỹy\u0303 " +
	"がか\u3099 ぎき\u3099 ぐく\u3099 げけ\u3099 ごこ\u3099 ざさ\u3099 じし\u3099 ずす\u3099 ぜせ\u3099 ぞそ\u3099 だた\u3099 ぢち\u3099 づつ\u3099 でて\u3099 どと\u3099 ばは\u3099 ぱは\u309a " +
	"びひ\u3099 ぴひ\u309a ぶふ\u3099 ぷふ\u309a べへ\u3099 ぺへ\u309a ぼほ\u3099 ぽほ\u309a ゔう\u3099 ゞゝ\u3099 ガカ\u3099 ギキ\u3099 グク\u3099 ゲケ\u3099 ゴコ\u3099 ザサ\u3099 ジシ\u3099 " +
	"ズス\u3099 ゼセ\u3099 ゾソ\u3099 ダタ\u3099 ヂチ\u3099 ヅツ\u3099 デテ\u3099 ドト\u3099 バハ\u3099 パハ\u309a ビヒ\u3099 ピヒ\u309a ブフ\u3099 プフ\u309a ベヘ\u3099 ペヘ\u309a ボホ\u3099 " +
	"ポホ\u309a ヴウ\u3099 ヷワ\u3099 ヸヰ\u3099 ヹヱ\u3099 ヺヲ\u3099 ヾヽ\u3099"

var decomposed = func() *strings.Replacer {
	var pairs []string
	for _, p := range strings.Fields(accented) {
		_, n := utf8.DecodeRuneInString(p)
		pairs = append(pairs, p[:n], p[n:])
	}
	return strings.NewReplacer(pairs...)
}()

// unseen tells whether r leaves nothing to see: controls, formats, variation selectors and letters without a shape.
func unseen(r rune) bool {
	return !unicode.IsGraphic(r) || unicode.Is(unicode.Variation_Selector, r) || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || r == 0x2800
}

// looks is s as a reader tells it from other words: spacing, case, hidden characters and the way accents are stored make no difference.
func looks(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unseen(r):
			return -1
		}
		return unicode.ToLower(r)
	}, s)), " ")
	out := []rune(decomposed.Replace(s))
	for i := 0; i < len(out); i++ {
		from := i
		for i < len(out) && unicode.Is(unicode.Mn, out[i]) {
			i++
		}
		slices.Sort(out[from:i])
	}
	return string(out)
}

func looksSame(a, b string) bool { return looks(a) == looks(b) }
