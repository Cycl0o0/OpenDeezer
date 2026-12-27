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
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.0.0/opendeezer-tui-darwin-arm64"
      sha256 "f0cd1d824fd1f9a3fa8359cc43f8b5d4cc23ad5acd978dadc02cba67c9d803e8"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.0.0/opendeezer-tui-darwin-amd64"
      sha256 "50d2bfcb2a399eca54f2403924460fed3cb12e80e708a68782f0fc178413eac0"
    end
  end

  on_linux do
    depends_on "alsa-lib"

    on_arm do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.0.0/opendeezer-tui-linux-arm64"
      sha256 "fc860421061752dafbb8ed3bdf50dbd9319555274de744a9e0644d07f202abc0"
    end
    on_intel do
      url "https://github.com/Cycl0o0/OpenDeezer/releases/download/v4.0.0/opendeezer-tui-linux-amd64"
      sha256 "dd17d7fc304f67e2120726a3257a803fd698a10f56ab48d2c2201eb12852a5ff"
    end
  end

  def install
    bin.install Dir["*"].first => "opendeezer"
  end

  test do
    assert_match "opendeezer", shell_output("#{bin}/opendeezer -version")
  end
end
