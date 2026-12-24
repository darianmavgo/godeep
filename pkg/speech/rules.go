package speech

import "strings"

// Spelling to sound. Each rule is LEFT[LETTERS]RIGHT=PHONEMES: the letters
// are said so when what is around them fits. The first rule that fits wins.
// In LEFT and RIGHT: space is the word's edge, # one or more vowels, :
// zero or more consonants, ^ one consonant, + one of e i y, . a voiced
// consonant, % an ending (e er es ed ing ely). After the rules of the US
// Naval Research Laboratory (Report 7948, 1976), shortened.
const ruleText = `
 [a] =AX
 [are] =AA R
 [ar]o=AX R
[ar]#=EH1 R
^[as]#=EY1 S
[a]wa=AX
[aw]=AO1
 :[any]=EH1 N IY
[a]^+#=EY1
#:[ally]=AX L IY
 [al]#=AX L
[again]=AX G EH1 N
#:[ag]e=IH JH
[a]^+:#=AE1
 :[a]^+ =EY1
[a]^%=EY1
 [arr]=AX R
[arr]=AE1 R
 :[ar] =AA1 R
[ar] =ER
[ar]=AA1 R
[air]=EH1 R
[ai]=EY1
[ay]=EY1
[au]=AO1
#:[al] =AX L
#:[als] =AX L Z
[alk]=AO1 K
[al]^=AO1 L
 :[able]=EY1 B AX L
[able]=AX B AX L
[ang]+=EY1 N JH
[a]=AE1
 [be]^#=B IH
[being]=B IY1 IH NG
 [both] =B OW1 TH
 [bus]#=B IH1 Z
[buil]=B IH1 L
[bb]=B
[b]=B
 [ch]^=K
^e[ch]=K
[ch]=CH
 s[ci]#=S AY1
[ci]a=SH
[ci]o=SH
[ci]en=SH
[c]+=S
[ck]=K
[com]%=K AH1 M
[cc]+=K S
[cc]=K
[c]=K
#:[ded] =D IH D
.e[d] =D
#:^e[d] =T
 [de]^#=D IH
 [do] =D UW1
 [does]=D AH1 Z
 [doing]=D UW1 IH NG
 [dow]=D AW1
[du]a=JH UW
[dg]e=JH
[dd]=D
[d]=D
#:[e] =
':^[e] =
 :[e] =IY1
#[ed] =D
#:[e]d =
[ev]er=EH1 V
[e]^%=IY1
[eri]#=IY1 R IY
[eri]=EH1 R IH
#:[er]#=ER
[er]#=EH1 R
[er]=ER
 [even]=IY1 V EH N
#:[e]w=
t[ew]=UW1
s[ew]=UW1
r[ew]=UW1
d[ew]=UW1
l[ew]=UW1
z[ew]=UW1
n[ew]=UW1
j[ew]=UW1
th[ew]=UW1
ch[ew]=UW1
sh[ew]=UW1
[ew]=Y UW1
[e]o=IY1
#:s[es] =IH Z
#:c[es] =IH Z
#:g[es] =IH Z
#:z[es] =IH Z
#:x[es] =IH Z
#:ch[es] =IH Z
#:sh[es] =IH Z
#:[e]s =
#:[ely] =L IY
#:[ement]=M EH N T
[eful]=F UH L
[ee]=IY1
[earn]=ER1 N
 [ear]^=ER1
[ead]=EH1 D
#:[ea] =IY AX
[ea]su=EH1
[ea]=IY1
[eigh]=EY1
[ei]=IY1
 [eye]=AY1
[ey]=IY
[eu]=Y UW1
[e]=EH1
[ful]=F UH L
[ff]=F
[f]=F
[giv]=G IH1 V
 [g]i^=G
[ge]t=G EH1
su[gges]=G JH EH1 S
[gg]=G
 b#[g]=G
[g]+=JH
[great]=G R EY1 T
#[gh]=
[gh]=G
 [gn]=N
[gn] =N
[g]=G
 [hav]=HH AE1 V
 [here]=HH IY1 R
 [hour]=AW1 ER
[how]=HH AW1
[h]#=HH
[h]=
 [in]=IH N
 [i] =AY1
[in]d=AY1 N
[ier]=IY ER
#:r[ied] =IY D
[ied] =AY1 D
[ien]=IY EH N
[ie]t=AY1 EH
 :[i]%=AY1
[i]%=IY
[ie]=IY1
[i]^+:#=IH1
[ir]#=AY1 R
[iz]%=AY1 Z
[is]%=AY1 Z
[i]d%=AY1
+^[i]^+=IH
[i]t%=AY1
#:^[i]^+=IH
[i]^y =IH1
[i]^+=AY1
[ir]=ER1
[igh]=AY1
[ild]=AY1 L D
[ign] =AY1 N
[ign]^=AY1 N
[ign]%=AY1 N
[ique]=IY1 K
[i]=IH1
[j]=JH
 [k]n=
[k]=K
[lo]c#=L OW1
l[l]=
#:^[l]%=AX L
[lead]=L IY1 D
[l]=L
[mov]=M UW1 V
[mm]=M
[m]=M
e[ng]+=N JH
[ng]r=NG G
[ng]#=NG G
[ngl]%=NG G AX L
[ng]=NG
[nk]=NG K
 [now] =N AW1
[nn]=N
[n]=N
[of] =AX V
[orough]=ER1 OW
#:[or] =ER
#:[ors] =ER Z
[or]=AO1 R
 [one]=W AH1 N
[ow]=OW1
 [over]=OW1 V ER
[ov]=AH1 V
[o]^%=OW1
[o]^en=OW1
[o]^i#=OW1
[ol]d=OW1 L
[ought]=AO1 T
[ough]=AH1 F
 [ou]=AW1
h[ou]s#=AW1
[ous]=AX S
[our]=AO1 R
[ould]=UH1 D
^[ou]^l=AH1
[oup]=UW1 P
[ou]=AW1
[oy]=OY1
[oing]=OW1 IH NG
[oi]=OY1
[oor]=AO1 R
[ook]=UH1 K
[ood]=UH1 D
[oo]=UW1
[o]e=OW1
[o] =OW1
[oa]=OW1
 [only]=OW1 N L IY
 [once]=W AH1 N S
c[o]n=AA1
[o]ng=AO1
 :^[o]n=AH1
i[on]=AX N
#:[on] =AX N
#^[on]=AX N
[o]st =OW1
[of]^=AO1 F
[other]=AH1 DH ER
[oss] =AO1 S
#:^[om]=AH M
[o]=AA1
[ph]=F
[peop]=P IY1 P
[pow]=P AW1
[put] =P UH1 T
[pp]=P
[p]=P
[quar]=K W AO1 R
[qu]=K W
[q]=K
 [re]^#=R IY
[rr]=R
 [wr]=R
[r]=R
[sh]=SH
#[sion]=ZH AX N
[some]=S AH1 M
#[sur]#=ZH ER
[sur]#=SH ER
#[su]#=ZH UW
#[ssu]#=SH UW
#[sed] =Z D
ou[s]e =S
#[s]#=Z
[said]=S EH1 D
^[sion]=SH AX N
[s]s=
.[s] =Z
#:.e[s] =Z
#:^#[s] =S
u[s] =S
 :#[s] =Z
 [sch]=S K
[s]c+=
#[sm]=Z M
[s]=S
 [the] =DH AX
[to] =T UW1
[that] =DH AE1 T
 [this] =DH IH1 S
 [they]=DH EY1
 [there]=DH EH1 R
[ther]=DH ER
[their]=DH EH1 R
 [than] =DH AE1 N
 [them] =DH EH1 M
 [these] =DH IY1 Z
 [then]=DH EH1 N
[through]=TH R UW1
[those]=DH OW1 Z
[though] =DH OW1
 [thus]=DH AH1 S
[th]=TH
#:[ted] =T IH D
s[ti]#n=CH
[ti]o=SH
[ti]a=SH
[tien]=SH AX N
[tur]#=CH ER
[tu]a=CH UW
 [two]=T UW1
[tch]=CH
[tt]=T
[t]=T
 [un]i=Y UW N
 [un]=AH N
 [upon]=AX P AO1 N
t[ur]#=UH1 R
[ur]#=Y UH1 R
[ur]=ER1
[u]^ =AH1
[u]^^=AH1
[uy]=AY1
 g[u]#=
g[u]%=
g[u]#=W
t[u]=UW1
s[u]=UW1
r[u]=UW1
d[u]=UW1
l[u]=UW1
n[u]=UW1
j[u]=UW1
[u]=Y UW1
[view]=V Y UW1
[v]=V
 [were]=W ER1
[wa]s=W AA1
[wa]t=W AA1
[where]=WH EH1 R
[what]=WH AA1 T
[whol]=HH OW1 L
[who]=HH UW1
[wh]=W
[war]=W AO1 R
[wor]^=W ER1
[wr]=R
[w]=W
 [x]=Z
[x]=K S
[young]=Y AH1 NG
 [you]=Y UW1
 [yes]=Y EH1 S
 [y]=Y
#:^[y] =IY
#:^[y]i=IY
 :[y] =AY1
 :[y]#=AY1
 :[y]^+:#=IH1
 :[y]^#=AY1
[y]=IH1
[zz]=Z
[z]=Z
`

// words are the ones the rules get wrong, and the names of letters (a#).
var words = func() map[string][]string {
	m := map[string][]string{}
	for _, l := range strings.Split(strings.TrimSpace(`
a#=EY1|b#=B IY1|c#=S IY1|d#=D IY1|e#=IY1|f#=EH1 F|g#=JH IY1|h#=EY1 CH|i#=AY1|j#=JH EY1|k#=K EY1|l#=EH1 L|m#=EH1 M
n#=EH1 N|o#=OW1|p#=P IY1|q#=K Y UW1|r#=AA1 R|s#=EH1 S|t#=T IY1|u#=Y UW1|v#=V IY1|w#=D AH1 B AX L Y UW|x#=EH1 K S|y#=W AY1|z#=Z IY1
godeep=G OW1 D IY1 P|gomium=G OW1 M IY AX M|go=G OW1|deep=D IY1 P|files=F AY1 L Z|file=F AY1 L|sqlite=S IY1 K W AX L AY T|wifi=W AY1 F AY|bluetooth=B L UW1 T UW TH
zero=Z IH1 R OW|four=F AO1 R|eight=EY1 T|seven=S EH1 V AX N|eleven=IH L EH1 V AX N|thirty=TH ER1 T IY|hundred=HH AH1 N D R AX D|thousand=TH AW1 Z AX N D|million=M IH1 L Y AX N
of=AX V|was=W AA1 Z|is=IH1 Z|his=HH IH1 Z|has=HH AE1 Z|as=AE1 Z|says=S EH1 Z|with=W IH1 DH|your=Y AO1 R|are=AA1 R|done=D AH1 N|gone=G AO1 N|none=N AH1 N|live=L IH1 V|give=G IH1 V|give=G IH1 V
window=W IH1 N D OW|windows=W IH1 N D OW Z|desktop=D EH1 S K T AA P|terminal=T ER1 M IH N AX L|battery=B AE1 T ER IY|monitor=M AA1 N IH T ER|screenshot=S K R IY1 N SH AA T|screenshots=S K R IY1 N SH AA T S
search=S ER1 CH|settings=S EH1 T IH NG Z|narrator=N AE1 R EY T ER|notification=N OW T IH F IH K EY1 SH AX N|notifications=N OW T IH F IH K EY1 SH AX N Z|volume=V AA1 L Y UW M|machine=M AX SH IY1 N
computer=K AX M P Y UW1 T ER|system=S IH1 S T AX M|trash=T R AE1 SH|folder=F OW1 L D ER|directory=D ER EH1 K T ER IY|document=D AA1 K Y AX M AX N T|documents=D AA1 K Y AX M AX N T S|connected=K AX N EH1 K T IH D
right=R AY1 T|left=L EH1 F T|charger=CH AA1 R JH ER|error=EH1 R ER|minute=M IH1 N AX T|minutes=M IH1 N AX T S|people=P IY1 P AX L|password=P AE1 S W ER D|device=D IH V AY1 S|devices=D IH V AY1 S IH Z
click=K L IH1 K|open=OW1 P AX N|taken=T EY1 K AX N|percent=P ER S EH1 N T|equals=IY1 K W AX L Z|slash=S L AE1 SH|plus=P L AH1 S|key=K IY1|keys=K IY1 Z|menu=M EH1 N Y UW|kernel=K ER1 N AX L|shell=SH EH1 L|off=AO1 F|on=AA1 N
hello=HH AX L OW1|world=W ER1 L D|water=W AO1 T ER|any=EH1 N IY|many=M EH1 N IY|very=V EH1 R IY|every=EH1 V R IY|been=B IH1 N|come=K AH1 M|because=B IH K AH1 Z|image=IH1 M IH JH|picture=P IH1 K CH ER
low=L OW1|shows=SH OW1 Z|show=SH OW1|screen=S K R IY1 N|this=DH IH1 S|plug=P L AH1 G|notes=N OW1 T S|downloads=D AW1 N L OW D Z|pictures=P IH1 K CH ER Z|program=P R OW1 G R AE M|process=P R AA1 S EH S|memory=M EH1 M ER IY`), "\n") {
		for _, e := range strings.Split(l, "|") {
			w, ph, _ := strings.Cut(e, "=")
			m[w] = strings.Fields(ph)
		}
	}
	return m
}()

type rule struct {
	left, letters, right string
	out                  []string
}

var rules = func() map[byte][]rule {
	m := map[byte][]rule{}
	for _, l := range strings.Split(ruleText, "\n") {
		i, j, k := strings.IndexByte(l, '['), strings.IndexByte(l, ']'), strings.LastIndexByte(l, '=')
		if i < 0 {
			continue
		}
		r := rule{left: l[:i], letters: l[i+1 : j], right: l[j+1 : k], out: strings.Fields(l[k+1:])}
		m[r.letters[0]] = append(m[r.letters[0]], r)
	}
	return m
}()

func isVowel(c byte) bool     { return strings.IndexByte("aeiouy", c) >= 0 }
func isConsonant(c byte) bool { return c >= 'a' && c <= 'z' && !isVowel(c) }
func isVoiced(c byte) bool    { return strings.IndexByte("bdvgjlmnrwz", c) >= 0 }

// fitsRight matches pat against w from i on.
func fitsRight(pat, w string, i int) bool {
	for p := 0; p < len(pat); p++ {
		switch c := pat[p]; c {
		case '#':
			if !isVowel(w[i]) {
				return false
			}
			for isVowel(w[i]) {
				i++
			}
			continue
		case ':':
			for isConsonant(w[i]) {
				i++
			}
			continue
		case '^':
			if !isConsonant(w[i]) {
				return false
			}
		case '.':
			if !isVoiced(w[i]) {
				return false
			}
		case '+':
			if strings.IndexByte("eiy", w[i]) < 0 {
				return false
			}
		case '%':
			for _, e := range []string{"ing", "ely", "er", "es", "ed", "e"} {
				if strings.HasPrefix(w[i:], e) && (w[i+len(e)] == ' ' || e == "er") {
					return true
				}
			}
			return false
		default:
			if w[i] != c {
				return false
			}
		}
		if i < len(w)-1 {
			i++
		}
	}
	return true
}

// fitsLeft matches pat against w backwards from i.
func fitsLeft(pat, w string, i int) bool {
	for p := len(pat) - 1; p >= 0; p-- {
		switch c := pat[p]; c {
		case '#':
			if !isVowel(w[i]) {
				return false
			}
			for isVowel(w[i]) {
				i--
			}
			continue
		case ':':
			for isConsonant(w[i]) {
				i--
			}
			continue
		case '^':
			if !isConsonant(w[i]) {
				return false
			}
		case '.':
			if !isVoiced(w[i]) {
				return false
			}
		case '+':
			if strings.IndexByte("eiy", w[i]) < 0 {
				return false
			}
		default:
			if w[i] != c {
				return false
			}
		}
		if i > 0 {
			i--
		}
	}
	return true
}

// word is one word's phonemes.
func word(s string) []string {
	if ph, ok := words[s]; ok {
		return ph
	}
	w := " " + s + " "
	var out []string
	for i := 1; i < len(w)-1; {
		hit := false
		for _, r := range rules[w[i]] {
			if strings.HasPrefix(w[i:], r.letters) && fitsLeft(r.left, w, i-1) && fitsRight(r.right, w, i+len(r.letters)) {
				out = append(out, r.out...)
				i += len(r.letters)
				hit = true
				break
			}
		}
		if !hit {
			i++ // an apostrophe, or a letter with no sound
		}
	}
	// One stress a word: the first full vowel keeps it.
	seen := false
	for i, p := range out {
		if strings.HasSuffix(p, "1") {
			if seen {
				out[i] = strings.TrimSuffix(p, "1")
			}
			seen = true
		}
	}
	return out
}

// Phonemes is text as phonemes (ARPAbet; 1 marks the stressed vowel), with
// "," "." "?" for pauses and " " between words.
func Phonemes(text string) []string {
	var out []string
	for _, w := range Words(text) {
		if w == "," || w == "." || w == "?" {
			out = append(out, w)
			continue
		}
		if len(out) > 0 {
			out = append(out, " ")
		}
		for _, p := range word(w) {
			switch p { // the affricates are two sounds
			case "CH":
				out = append(out, "T", "SH")
			case "JH":
				out = append(out, "D", "ZH")
			case "WH":
				out = append(out, "W")
			default:
				out = append(out, p)
			}
		}
	}
	return out
}
