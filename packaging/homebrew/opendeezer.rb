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
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.0/opendeezer-tui-darwin-arm64"
      sha256 "3385aaeda528dc081cb4b9128345ed36c76693aefa2e219a58ed1bc11636f5c8"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.0/opendeezer-tui-darwin-amd64"
      sha256 "bdd055816253a2fc74420360b2c0bb322bdb7f53c4f5c08696da661c4dbb3617"
    end
  end

  on_linux do
    depends_on "alsa-lib"

    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.0/opendeezer-tui-linux-arm64"
      sha256 "c8022ca1cc9cc9509601fe7e745ed3c4817ee1c47e0afc008399afba16dd612c"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.0/opendeezer-tui-linux-amd64"
      sha256 "5add2e6996757ac28ed3faf9786b8406633fa358217df39f5ff6c7b46fdc12d8"
    end
  end

  def install
    bin.install Dir["*"].first => "opendeezer"
  end

  test do
    assert_match "opendeezer", shell_output("#{bin}/opendeezer -version")
  end
end
