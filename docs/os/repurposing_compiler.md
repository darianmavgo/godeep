Repurposing the Go Compiler. 

The compile turns a big pile of go files into a binary and it might also output to other file types. 

The embed feature can embed files of any kind into the binary and make them available as a virtual file system.  But the compiler doesn't evaluate files. 

Go compiler is crazy fast because it caches unchanged files. 

? Is the go compiler a naturally good compression format ? If it's nothing more than a an embed and a pile of files how does it compare to 7z?  It shouldn't be because it includes the go runtime.

? What other files does the compiler validate?
Templates aren't go.  I don't remember if the compiler checks template files at compile time. 

So is go compiler fast because the types of files it's inputting so limited? 

Possible Purposes in GoDeep: 
Compression standard. 
Replacement for html.  Since html is basically a standard for different mimetypes to all be referenced in one file: structure, style, script, images, video, streams. 

? How is GoHugo different from the Go compiler? 
hugo reads a lot more variety of files.
hugo is basically server side html and templates combined.

So Go Compiler can easily check that files are present at compile time.
