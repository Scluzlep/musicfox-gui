package fonts

import _ "embed"

var (
	//go:embed Barlow-Regular.ttf
	BarlowRegular []byte

	//go:embed Barlow-Medium.ttf
	BarlowMedium []byte

	//go:embed Barlow-SemiBold.ttf
	BarlowSemiBold []byte

	//go:embed Barlow-Bold.ttf
	BarlowBold []byte
)
