# Homebrew formula for the OpenDeezer terminal client.
#
# Installs the prebuilt TUI binary from the GitHub release. Update the version in
# the four URLs and the four `sha256` values on each release (the release
# `checksums` job prints them as SHA256SUMS.txt); Homebrew reads the version from
# the URLs. Place this in a tap, e.g. Cycl0o0/homebrew-tap, then:
#   brew install Cycl0o0/tap/opendeezer
class Opendeezer < Formula
  desc "Native terminal client for browsing and streaming a Deezer library"
  homepage "https://github.com/Cycl0o0/OpenDeezer"
  license "AGPL-3.0-only"

  on_macos do
    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.0/opendeezer-tui-darwin-arm64"
      sha256 "ade406cf60dd3e371ea506399c74ba0a7b5caeadcf2b5ea4c7816e356e0db1df"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.0/opendeezer-tui-darwin-amd64"
      sha256 "ae581d1a2052e760ea27be2206cf6766b283effda5f71043a7f200d299ca248b"
    end
  end

  on_linux do
    depends_on "alsa-lib"

    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.0/opendeezer-tui-linux-arm64"
      sha256 "f2803598758e6e647d21445193f52eb2e1a022f63e7f31ae9ae12a44fa7ee656"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.0/opendeezer-tui-linux-amd64"
      sha256 "41c6c777f027e1d25bf9066c056c8d25544d5a78e2b484ef28ade1c3e2912295"
    end
  end

  def install
    bin.install Dir["*"].first => "opendeezer"
  end

  test do
    assert_match "opendeezer", shell_output("#{bin}/opendeezer -version")
  end
end
