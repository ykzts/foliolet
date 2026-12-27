package delivery

import "testing"

func TestMatchFindsWords(t *testing.T) {
	for _, tc := range []struct {
		operand string
		text    string
		want    bool
	}{
		// The examples in the Contentful documentation.
		{`my cat is blue`, "My cat is blue", true},
		{`my cat is blue`, "Blue is the color of my cat", true},
		{`my cat is blue`, "My caterpillar is blue", true},
		{`my cat is blue`, "My cat is red", false},
		{`my cat is blue`, "My dog is a great blue one", false},
		{`"my cat is blue"`, "Look: my cat is blue!", true},
		{`"my cat is blue"`, "Blue is the color of my cat", false},
		{`"my cat is blue"`, "My caterpillar is blue", false},
		{`"my cat is blue" summer london`, "London in summertime. My cat is blue.", true},
		{`"my cat is blue" summer london`, "In summer my cat is blue", false},
		{`house`, "Household", true},

		// Terms only match at the start of a word.
		{`tent`, "content", false},
		{`cat`, "concatenate", false},
		{`contents`, "content", false},
		{`"cat blue"`, "blue cat", false},
		{`"cat blue`, "blue cat", true},
		{`cat"blue`, "blue cat", false},
		{`"cat""blue"`, "blue cat", true},

		// Short terms are ignored next to others.
		{`a cat`, "cat", true},
		{`"a" cat`, "cat", true},
		{`"vitamin c"`, "Vitamin C", true},
		{`"vitamin c"`, "Vitamin D", false},

		// Punctuation separates words that must stay together.
		{`lo-mas`, "lo-master", true},
		{`lo-master`, "lodge master", false},
		{`lo-master`, "master lo", false},
		{`I'm`, "Now I'm here", true},
		{`I'm`, "I make", false},
		{`Q&A`, "q&a", true},
		{`Q&A`, "Q&Answers", false},
		{`(cat).`, "cat", true},
		{`snake`, "a_snake_case", true},
		{`example.com/he`, "See https://www.example.com/help/", true},
		{`v2.5`, "V2.51", false},
		{`v2.51`, "V2.51", true},
		{`"done next"`, "Done ✔️ next", true},

		{`ÉCO`, "école", true},
		{`eco`, "école", false},
		{`コンテンツ`, "「コンテンツ管理」の基本", true},
		{`管理`, "コンテンツ管理", false},
		{`東京 青い猫`, "青い猫、東京の夏。", true},
		{`"東京"`, "東京の夏", false},
		{`"東京 タワー"`, "東京・タワー", true},
		{`時々`, "時々雨", true},
		{`cat`, "", false},
	} {
		if got := matchesText(parseMatch(tc.operand), tc.text); got != tc.want {
			t.Errorf("%s in %q: got %t, want %t", tc.operand, tc.text, got, tc.want)
		}
	}
}

func TestMatchIgnoresShortTerms(t *testing.T) {
	for _, operand := range []string{"", " ", `""`, `"`, "a", "a b", `"a"`, "猫", "C++", "--", "️️"} {
		if terms := parseMatch(operand); len(terms) != 0 {
			t.Errorf("%q: got %v", operand, terms)
		}
	}
}
