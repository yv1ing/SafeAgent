package console

import "testing"

func TestPasswordPolicyRequiresLengthAndCharacterClasses(t *testing.T) {
	cases := map[string]bool{
		"Short1A":                 false,
		"lowercasepassword1234":   false,
		"UPPERCASEPASSWORD1234":   false,
		"LongEnoughWithUpperAnd1": true,
	}
	for password, expected := range cases {
		if ValidPassword(password) != expected {
			t.Fatalf("%q: expected %v", password, expected)
		}
	}
}
