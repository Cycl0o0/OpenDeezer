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
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.1/opendeezer-tui-darwin-arm64"
      sha256 "5b6c7e74accd07f68befdb4a6fed9a5cdb4387706aa01a0f06e5027fc4572a1d"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.1/opendeezer-tui-darwin-amd64"
      sha256 "ae3febddceec64c29cff99cf9a88dc4e1c76073e13376f1e0de6c35aecfac867"
    end
  end

  on_linux do
    depends_on "alsa-lib"

    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.1/opendeezer-tui-linux-arm64"
      sha256 "73dd9cc226bbeb3df3e3753ebd6095968b3526cb9f00d3f52688410e7a118b47"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.1.1/opendeezer-tui-linux-amd64"
      sha256 "90d92fc8337090d2903b91a5ae67adff0881238c956bb1e35337f93f84e50173"
    end
  end

  def install
    bin.install Dir["*"].first => "opendeezer"
  end

  test do
    assert_match "opendeezer", shell_output("#{bin}/opendeezer -version")
  end
end
