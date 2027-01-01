// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// wordSet is words in small letters without accents.
type wordSet map[string]bool

func setOf(words string) wordSet {
	set := wordSet{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

// has is whether word is one of the set, in any case, with accents or without.
func (s wordSet) has(word string) bool {
	return s[strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		case r == 'đ':
			return 'd'
		}
		return r
	}, norm.NFD.String(strings.ToLower(word)))]
}

var (
	// titles come before a name, and suffixes after it.
	titles   = setOf(`dr dra prof profa professor mr mrs ms miss mx sir herr frau dipl ing med mag sr sra srta senor senora mme mlle`)
	suffixes = setOf(`jr sr ii iii iv phd md dds esq mba msc bsc cpa rn pe jd llm meng beng`)

	// notAPerson is what a company, a team or a shared account calls itself.
	notAPerson = setOf(`the my your our no and und of for by with
		team group company corp corporation inc incorporated ltd limited llc gmbh plc srl bv ag
		labs lab studio studios software systems solutions technologies technology tech digital media design
		consulting services service agency foundation association university school institute hospital church club
		support admin administrator root sales info billing office account accounts user users guest test tester testing demo
		developer developers engineering marketing operations ops security official bot robot robotics
		anonymous unknown name nobody noreply null undefined none deleted`)

	// notFirst is what a first word may be that is no first name: a part of a
	// family name, half of a first name, or a rank.
	notFirst = setOf(`de da do dos das del della di du la le las los van von der den ter ten zu zur el al bin ibn bint abu
		abd abdul abdel abdal st saint san santa mac mc md
		captain capt major colonel col general gen lieutenant lt sergeant sgt officer reverend rev father brother sister
		pastor rabbi imam sheikh judge president king queen prince princess lord lady dame madam madame monsieur uncle aunt`)

	// familyFirst is family names, in Latin letters, of the languages that put
	// them first: nothing else tells which of two words is one. Some are first
	// names elsewhere, and those get none either.
	familyFirst = setOf(`
		nagy kovacs toth szabo horvath varga kiss kis molnar nemeth farkas balogh balog papp pap lakatos takacs juhasz
		meszaros olah racz fekete szilagyi torok feher gal szucs orsos kocsis fodor pinter szalai sipos magyar gulyas biro
		kiraly katona boros fazekas somogyi fulop orosz vincze veres hegedus deak budai illes szoke borbely vass vas bognar
		halasz lengyel barta gaspar hajdu soos major bodnar szekely szekeres kozma pasztor dudas virag szalay szanto
		nguyen tran le pham huynh hoang phan vu vo dang bui do ho ngo duong ly dinh doan trinh truong lam mai cao dao ha luu
		luong thai chau ta phung to vuong quach van trieu ton thach
		kim lee yi rhee park pak bak choi choe jung jeong chung chong kang gang cho jo yoon yun jang chang lim im han oh seo suh
		shin sin kwon gwon hwang an ahn song yoo yu ryu hong jeon jun ko go moon mun son sohn yang bae baek paik heo hur nam
		shim sim noh roh kwak sung seong cha joo ju woo koo ku min na jin um eom chae won bang byun chun cheon pyo ma
		wang li zhang liu chen zhao huang zhou wu xu sun zhu hu guo he gao lin luo zheng liang xie tang deng feng xiao cheng cao
		zeng peng cai pan tian dong yuan yu ye jiang du su wei lu lv lyu ding ren yao shen zhong tan fan jin shi liao jia
		xia fu fang zou xiong bai meng qin qiu hou yan xue lei long duan hao kong shao mao wan gu lai wen shang pang
		mo nie qian qi tao tong xiang yin yi zhan zhuang zuo zong ni niu ouyang situ sima ba
		wong chan cheung cheng leung lau ng ho kwok kwong tse tsang tsai yeung yip yuen fung mak kwan poon chow chu chiu choy
		chin lui lok lo law liew loh lum mok ong oei goh gan teo toh tay teh koh khoo khoong seah sim soh yap yeo yeoh heng hsu
		hsieh hsiao hung kuo chiang tseng tsui szeto au siu sze shum
		sato suzuki takahashi tanaka watanabe ito yamamoto nakamura kobayashi kato yoshida yamada sasaki yamaguchi matsumoto
		inoue kimura hayashi saito shimizu yamazaki yamasaki mori abe ikeda hashimoto ishikawa yamashita ogawa ishii hasegawa
		goto okada kondo maeda fujita endo aoki sakamoto murakami ota kaneko fujii fukuda nishimura miura takeuchi nakagawa
		okamoto matsuda harada nakano ono ohno tamura fujiwara nakayama ishida kojima wada morita uchida shibata sakai kudo
		yokoyama miyazaki miyamoto ueda takagi ando taniguchi maruyama imai takada fujimoto murata takeda ueno sugiyama masuda
		sugawara hirano otsuka chiba kubo matsui iwasaki sakurai kinoshita noguchi matsuo nomura kikuchi sano onishi sugimoto
		arai hamada ichikawa furukawa mizuno komatsu shimada koyama nakajima honda oda iwata higuchi kawasaki kawaguchi
		matsushita nakashima oshima hattori tsuchiya ishibashi kawakami kawamura araki
		chea keo meas nhem prak sok hun`)

	// hungarianGiven is first names that are mostly Hungarian: last in a name,
	// they say that the family name is first, whichever it is.
	hungarianGiven = setOf(`istvan jozsef janos laszlo zoltan sandor ferenc gabor attila tamas zsolt tibor gyula csaba lajos
		miklos gyorgy balazs krisztian gergo gergely bence akos szabolcs levente imre erzsebet ilona katalin zsuzsanna
		ildiko eszter reka zsofia judit andras eniko orsolya aniko boglarka timea krisztina tunde emese`)
)
