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
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.0/webplug-darwin-arm64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.0/webplug-darwin-amd64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.0/webplug-linux-arm64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
    end
    on_intel do
      url "https://github.com/chavisnguyen/webplug/releases/download/v0.1.0/webplug-linux-amd64.tar.gz"
      sha256 "0000000000000000000000000000000000000000000000000000000000000000"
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
