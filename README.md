# What am I
Are you like me and keep a terminal tab open almost exclusively for running git commands while working on a project?  Tired of having to type `git` in front of every single task?  Look no further than this amazing wonder-tool: `gitsh`!

Similar to your favorite other shells, it has history, tab complete, and even knows about your custom git commands! Wow!

The supremely lazy developer who for whatever reason still refuses to let a robot handle all their version history can now get out of typing 4 characters every now and then!  Amazing!  We love it!

But wait there's more!  Just hit the `return` key (or `enter` maybe idfk your keyboard) to see the results of `git status`! SO MUCH TYPING TIME AND EFFORT SAVED!!!  SO FAST TO CHECK!!

But wait... there's more!!  Since this is written in Golang it is super portable!  Ooooh!  And even if you recompile it EACH TIME you use it, startup and execution time is nearly imperceptible to humans!  OH. MY. GOD. SOOO FAST!  We love fast terminals!  We love fast software!

Get your copy _TODAY_!!

# Requirements
Git already installed (`brew install git` or etc).

# Full list of features and special commands
See the in-shell help or near the top of `main.go` for this info.

# Test it out real quick!
`go run main.go`

# Building for actual use
Minimum version of Golang required is 1.23.0 (because use of `x/term`) but recommended is 1.26.0 or newer.
To build binaries:

 ```sh
go build -ldflags="-s -w" -o gitsh .

# Cross compiling examples:
GOOS=darwin  GOARCH=arm64 go build -ldflags="-s -w" -o gitsh-mac-arm .
GOOS=darwin  GOARCH=amd64 go build -ldflags="-s -w" -o gitsh-mac-intel .
GOOS=linux   GOARCH=amd64 go build -ldflags="-s -w" -o gitsh-linux .
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o gitsh.exe .
 ```

`-ldflags="-s -w"` omits symbol table and other debugging information, shrinking final binary by a bit.  Feel free to do a simple `go build -o gitsh .` instead if you want.

# Install
If you want it to be globally accessible, regardless of which shell you use:
```sh
# For one user (recommended):
cp gitsh ~/.local/bin/

# For all users
sudo mkdir -p /usr/local/bin
sudo cp gitsh /usr/local/bin/

# On MacOS you might also have to do something like this
xattr -d com.apple.quarantine /usr/local/bin/gitsh
```

If you plan on making changes to this project you can do a symlink to your build folder instead of copying the binary, so they are automatically applied globally on rebuild.
