class Webplug < Formula
  desc "Turn logged-in websites into a local MCP Tool Router"
  homepage "https://github.com/chavisnguyen/webplug"
  license "MIT"

  # NOTE: `url`/`sha256` below are rewritten on every published Release by
  # the "Release assets" workflow (.github/workflows/release.yml). Do not edit
  # by hand. (`version` is inferred from the tag in the URL.)
  livecheck do
    url :homepage
    strategy :github_latest
  end

  on_macos do
    on_arm do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.2/webplug-darwin-arm64.tar.gz"
      sha256 "9fbe97cfdaed0a8bbe5005f27417c84f6ac4eb5c9a0202616d3831bd7e90dba5"
    end
    on_intel do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.2/webplug-darwin-amd64.tar.gz"
      sha256 "95829c6b388032e3a309072bb2129cf756430181dff21e82fd8f60ad54e40b07"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.2/webplug-linux-arm64.tar.gz"
      sha256 "1c96d9dc950467d55848c6a2983ecb6b7b8060e927a9bbe4a7b8c42d17cb0547"
    end
    on_intel do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.2/webplug-linux-amd64.tar.gz"
      sha256 "91354da7290d9e616081e0e80e1903fd5a28ce65fd2d0c6ac589637b29f5f438"
    end
  end

  def install
    bin.install "webplug"
  end

  service do
    run [opt_bin/"webplug", "serve"]
    keep_alive true
    log_path var/"log/webplug.log"
    error_log_path var/"log/webplug.log"
  end

  def caveats
    <<~EOS
      Download Playwright WebKit once (~79 MB) before or after starting the service:
        webplug setup
        brew services start webplug

      Then open http://127.0.0.1:3030 to connect accounts.
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/webplug version")
  end
end
