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
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.1/opendeezer-tui-darwin-arm64"
      sha256 "210807caf74968efe48b3410af7b9d771f97fe1d0bdb0668a69f4b01ba4d851d"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.1/opendeezer-tui-darwin-amd64"
      sha256 "c2ddcb3566e98f99d0849cc07b142fe56cecbbd6a071c52c3f3b4b5b7a6e8cdf"
    end
  end

  on_linux do
    depends_on "alsa-lib"

    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.1/opendeezer-tui-linux-arm64"
      sha256 "07dcc31fd92cb31cbe132aaae1acbe50383c007884dc85aee9dffde22f041df2"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v3.2.1/opendeezer-tui-linux-amd64"
      sha256 "2aba1b8fd927ee98859f91102a6f2a2c1e7850d95e375a131b19fff713cd1e18"
    end
  end

  def install
    bin.install Dir["*"].first => "opendeezer"
  end

  test do
    assert_match "opendeezer", shell_output("#{bin}/opendeezer -version")
  end
end
