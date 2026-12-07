//go:build windows

package secrets

import (
	"fmt"

	"github.com/danieljoos/wincred"
	"golang.org/x/sys/windows"
)

func diagnostic() string {
	v := windows.RtlGetVersion()
	s := fmt.Sprintf("Windows %d.%d build %d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	creds, err := wincred.List()
	if err != nil {
		return s + fmt.Sprintf(", liste des identifiants illisible (%v)", err)
	}
	return s + fmt.Sprintf(", %d identifiants dans le coffre", len(creds))
}
