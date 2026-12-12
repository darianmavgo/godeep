TableShell
Std In and Out and Error create rows of data.  Invisibly there's a column getting generated next to content that tracks if a row is std in out or err or something else. 
Features related to tracking history will just mean reporting the records in this table. 
A lot of commands like top or ls -la generate tables 
Top even creates a static header.  In Table Shell this will just be literal table. 
We'll support 1 level of nesting mean the std out will get an id and the this will create a table in sqlite that's the currently displayed one. 
Let's the make the history cache 4GB and LRU recycling space.  
This shell should feel like zsh but capture data like sqlite. 

Typing Commands + " " will yield a precreated header above the command where subcommands are the first column and named args of the command are columns to tab to

TableTerminal
Shell/Terminal will support arrow keys like expected.  Tabular data 


Cap nesting at a depth of 5. 

Table based UI. 
Start with a grid that is
