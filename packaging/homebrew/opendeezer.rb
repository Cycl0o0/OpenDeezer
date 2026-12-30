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
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.2/opendeezer-tui-darwin-arm64"
      sha256 "8ad0c6fec6109df459f6154b7617770cdcd2cc0cc4f3b6cf1bf00b7e0c94e4d4"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.2/opendeezer-tui-darwin-amd64"
      sha256 "5f2fd87804b51bf67b4fd0f67d7ca52309aa424f4bb582bfad0a7494d302dfaa"
    end
  end

  on_linux do
    depends_on "alsa-lib"

    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.2/opendeezer-tui-linux-arm64"
      sha256 "61d1fe868780f48fb2c682db50973d55032e75ef9741eae795c0520943d59fe9"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.2/opendeezer-tui-linux-amd64"
      sha256 "e399f5efb1533f3d33c78d35fa0d63828e94d30d05674dd06c311fb69224245b"
    end
  end

  def install
    bin.install Dir["*"].first => "opendeezer"
  end

  test do
    assert_match "opendeezer", shell_output("#{bin}/opendeezer -version")
  end
end
