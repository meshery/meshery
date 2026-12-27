/**
 * termynal.js
 * A lightweight, modern and extensible animated terminal window, using
 * async/await.
 *
 * @author Ines Montani <ines@ines.io>
 * @version 0.0.1
 * @license MIT
 */

 'use strict';

// Array of terminal count

const animatedTerminal = [];

// Function to check if element is in view

function inView(containerName) {
    var element = document.getElementById(containerName);
    if (!element) {
        return false;
    }

    var elementHeight = element.clientHeight;

    var windowHeight = window.innerHeight;

    var scrollY = window.scrollY || window.pageYOffset;

    var scrollPosition = scrollY + windowHeight;

    var elementPosition = element.getBoundingClientRect().top + scrollY + elementHeight;
 
    if (scrollPosition > elementPosition) {
        return true;
      }
      
      return false;
      }


 class Termynal {
     /**
      * Construct the widget's settings.
      * @param {(string|Node)=} container - Query selector or container element.
      * @param {Object=} options - Custom settings.
      * @param {string} options.prefix - Prefix to use for data attributes.
      * @param {number} options.startDelay - Delay before animation, in ms.
      * @param {number} options.typeDelay - Delay between each typed character, in ms.
      * @param {number} options.lineDelay - Delay between each line, in ms.
      * @param {number} options.progressLength - Number of characters displayed as progress bar.
      * @param {string} options.progressChar – Character to use for progress bar, defaults to █.
      * @param {number} options.progressPercent - Max percent of progress.
      * @param {string} options.cursor – Character to use for cursor, defaults to ▋.
      * @param {Object[]} lineData - Dynamically loaded line data objects.
      * @param {boolean} options.noInit - Don't initialise the animation.
      */
     constructor(container = '#termynal', options = {}) {
         this.container = (typeof container === 'string') ? document.querySelector(container) : container;
         this.pfx = `data-${options.prefix || 'ty'}`;
         this.startDelay = options.startDelay
             || parseFloat(this.container.getAttribute(`${this.pfx}-startDelay`)) || 600;
         this.typeDelay = options.typeDelay
             || parseFloat(this.container.getAttribute(`${this.pfx}-typeDelay`)) || 90;
         this.lineDelay = options.lineDelay
             || parseFloat(this.container.getAttribute(`${this.pfx}-lineDelay`)) || 1500;
         this.progressLength = options.progressLength
             || parseFloat(this.container.getAttribute(`${this.pfx}-progressLength`)) || 40;
         this.progressChar = options.progressChar
             || this.container.getAttribute(`${this.pfx}-progressChar`) || '█';
         const configuredPercent = parseFloat(this.container.getAttribute(`${this.pfx}-progressPercent`));
         this.progressPercent = Number.isFinite(options.progressPercent) ? options.progressPercent
             : (Number.isFinite(configuredPercent) ? configuredPercent : 100);
         this.cursor = options.cursor
             || this.container.getAttribute(`${this.pfx}-cursor`) || '▋';
         this.lineData = this.lineDataToElements(options.lineData || []);
         if (!options.noInit) this.init()
     }
 
     /**
      * Initialise the widget, get lines, clear container and start animation.
      */
     init() {
         // Appends dynamically loaded lines to existing line elements.
         this.lines = [...this.container.querySelectorAll(`[${this.pfx}]`)].concat(this.lineData);
 
         /** 
          * Calculates width and height of Termynal container.
          * If container is empty and lines are dynamically loaded, defaults to browser `auto` or CSS.
          */ 
         const containerStyle = getComputedStyle(this.container);
         this.container.style.width = containerStyle.width !== '0px' ? 
             containerStyle.width : undefined;
         this.container.style.minHeight = containerStyle.height !== '0px' ? 
             containerStyle.height : undefined;
 
         this.container.setAttribute('data-termynal', '');
         this.container.innerHTML = '';
         const divIndex = this.container.id;
         if (inView(divIndex)) {
             animatedTerminal.push(divIndex);
             this.start();
             return;
         }

         const startWhenVisible = () => {
             const started = animatedTerminal.includes(divIndex);
             if (!started && !inView(divIndex)) return;

             document.removeEventListener('scroll', startWhenVisible);
             document.body.removeEventListener('touchmove', startWhenVisible);
             if (started) return;
             animatedTerminal.push(divIndex);
             this.start();
         };

         document.addEventListener('scroll', startWhenVisible);
         document.body.addEventListener('touchmove', startWhenVisible, { passive: true });
     }
 
     /**
      * Start the animation and rener the lines depending on their data attributes.
      */
     async start() {
         await this._wait(this.startDelay);
 
         for (let line of this.lines) {
             const type = line.getAttribute(this.pfx);
             const delay = line.getAttribute(`${this.pfx}-delay`) || this.lineDelay;
 
             if (type == 'input') {
                 line.setAttribute(`${this.pfx}-cursor`, this.cursor);
                 await this.type(line);
                 await this._wait(delay);
             }
 
             else if (type == 'progress') {
                 await this.progress(line);
                 await this._wait(delay);
             }
 
             else {
                 this.container.appendChild(line);
                 await this._wait(delay);
             }
 
             line.removeAttribute(`${this.pfx}-cursor`);
         }
     }
 
     /**
      * Animate a typed line.
      * @param {Node} line - The line element to render.
      */
     async type(line) {
         const chars = [...line.textContent];
         const delay = line.getAttribute(`${this.pfx}-typeDelay`) || this.typeDelay;
         line.textContent = '';
         this.container.appendChild(line);
 
         for (let char of chars) {
             await this._wait(delay);
             line.textContent += char;
         }
     }
 
     /**
      * Animate a progress bar.
      * @param {Node} line - The line element to render.
      */
     async progress(line) {
         const length = Number(line.getAttribute(`${this.pfx}-progressLength`)
             || this.progressLength);
         const progressLength = Number.isFinite(length) ? Math.max(1, Math.floor(length)) : 40;
         const progressChar = line.getAttribute(`${this.pfx}-progressChar`)
             || this.progressChar;

         const override = parseFloat(line.getAttribute(`${this.pfx}-progressPercent`));
         const limit = Math.max(0, Math.min(100, Number.isFinite(override) ? override : this.progressPercent));
         line.textContent = '';
         this.container.appendChild(line);
 
         if (limit === 0) {
             line.textContent = '0%';
             return;
         }
         // Compare cell percentages directly so rounding the display cannot stop the bar early.
         for (let i = 1; i <= progressLength; i++) {
             await this._wait(this.typeDelay);
             const cellPercent = i * 100 / progressLength;
             const reachedLimit = cellPercent >= limit;
             const percent = reachedLimit ? limit : Math.min(limit, Math.round(cellPercent));
             const filled = cellPercent > limit ? i - 1 : i;
             line.textContent = `${progressChar.repeat(filled)} ${percent}%`;
             if (reachedLimit) {
                 break;
             }
         }
     }
 
     /**
      * Helper function for animation delays, called with `await`.
      * @param {number} time - Timeout, in ms.
      */
     _wait(time) {
         return new Promise(resolve => setTimeout(resolve, time));
     }
 
     /**
      * Converts line data objects into line elements.
      * 
      * @param {Object[]} lineData - Dynamically loaded lines.
      * @param {Object} line - Line data object.
      * @returns {Element[]} - Array of line elements.
      */
     lineDataToElements(lineData) {
         return lineData.map(line => {
             let div = document.createElement('div');
             div.innerHTML = `<span ${this._attributes(line)}>${line.value || ''}</span>`;
 
             return div.firstElementChild;
         });
     }
 
     /**
      * Helper function for generating attributes string.
      * 
      * @param {Object} line - Line data object.
      * @returns {string} - String of attributes.
      */
     _attributes(line) {
         let attrs = '';
         for (let prop in line) {
             attrs += this.pfx;
 
             if (prop === 'type') {
                 attrs += `="${line[prop]}" `
             } else if (prop !== 'value') {
                 attrs += `-${prop}="${line[prop]}" `
             }
         }
 
         return attrs;
     }
 }

/**
 * HTML API: If current script has container(s) specified, initialise Termynal.
 */
 if (document.currentScript && document.currentScript.hasAttribute('data-termynal-container')) {
    const containers = document.currentScript.getAttribute('data-termynal-container');
    if (containers) {
        containers.split('|')
            .forEach(container => new Termynal(container))
    }
}
     
 